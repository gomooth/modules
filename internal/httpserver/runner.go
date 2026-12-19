package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"server-api/internal/config"
	"server-api/internal/registry"
)

// Runner 通用 HTTP 端口运行器：三个端口（user/admin/openapi）的公共生命周期壳。
// 端口差异经 setup（中间件链构造）注入；路由一律经 registry 装配清单挂载。
type Runner struct {
	name string
	port registry.Port
	addr string

	setup  func(*gin.Engine)
	server *http.Server

	// shutdownTimeout 优雅关停预算：构造期定值（不参与热重载），<=0 取缺省
	// （config.DefaultShutdownTimeoutSeconds，10 秒）。
	// 需小于全局关停预算（framework manager 缺省 30 秒）——端口预算吃满时全局已先过期；
	// 高负载部署下预算过小会把优雅关停砍断成错误、进程以失败退出
	shutdownTimeout time.Duration
}

// NewRunner 构造端口运行器（配置此刻已加载：bootstrap 在 initialize 之后注册 apps）。
// shutdownTimeout 传 0 取缺省（[server].shutdown_timeout 未配置时的集中缺省值）。
func NewRunner(name string, port registry.Port, addr string, setup func(*gin.Engine), shutdownTimeout time.Duration) *Runner {
	if shutdownTimeout <= 0 {
		shutdownTimeout = time.Duration(config.DefaultShutdownTimeoutSeconds) * time.Second
	}
	return &Runner{
		name:            name,
		port:            port,
		addr:            addr,
		setup:           setup,
		shutdownTimeout: shutdownTimeout,
	}
}

// Start 启动端口：校验配置 → 组装引擎 → 挂载路由 → 同步绑定 → 异步服务。
// 绑定失败（地址占用等）属启动期错误当场返回；运行期 Serve 错误经
// ReportStartError 上报（触发全进程优雅关闭）。「listening」日志在绑定
// 成功后才打——调用方拿到 nil 返回即可确定端口已在accept。
func (r *Runner) Start() error {
	addr := strings.TrimSpace(r.addr)
	if len(addr) == 0 {
		return errors.New(r.name + " config invalid")
	}

	engine := gin.New()
	if r.setup != nil {
		r.setup(engine)
	}

	for _, mount := range registry.Routes(r.port) {
		mount(engine)
	}

	r.server = &http.Server{
		Addr:    addr,
		Handler: engine,
		// 慢请求头攻击（slowloris）防线：读头超时上限（业务端口对外暴露）
		ReadHeaderTimeout: 10 * time.Second,
	}

	// 同步绑定：失败即启动失败（fail-loud），不再延到异步上报路径
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("%s listen %s failed: %w", r.name, addr, err)
	}

	slog.Info(r.name+" listening and serving HTTP", "addr", addr)
	slog.Info(r.name + " starting...")

	go func() {
		if err := r.server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			ReportStartError(r.name, err)
		}
	}()

	return nil
}

// Shutdown 优雅关闭（[server].shutdown_timeout 预算，构造期定值、缺省 10 秒）。
func (r *Runner) Shutdown() error {
	defer slog.Info(r.name + " stop")

	ctx, cancel := context.WithTimeout(context.Background(), r.shutdownTimeout)
	defer cancel()

	if err := r.server.Shutdown(ctx); err != nil {
		return err
	}
	return nil
}
