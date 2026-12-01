package httpserver

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"server-api/internal/registry"
)

// Runner 通用 HTTP 端口运行器：三个端口（user/admin/openapi）的公共生命周期壳。
// 端口差异经 setup（中间件链构造）注入；路由一律经 registry 装配清单挂载。
type Runner struct {
	name   string
	port   registry.Port
	addr   string
	host   string
	setup  func(*gin.Engine)
	server *http.Server
}

// NewRunner 构造端口运行器（配置此刻已加载：bootstrap 在 initialize 之后注册 apps）。
func NewRunner(name string, port registry.Port, addr, host string, setup func(*gin.Engine)) *Runner {
	return &Runner{
		name:  name,
		port:  port,
		addr:  addr,
		host:  host,
		setup: setup,
	}
}

// Start 启动端口：校验配置 → 组装引擎 → 挂载路由 → 异步监听。
// 运行期监听错误经 ReportStartError 上报（触发全进程优雅关闭）。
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

	slog.Info(r.name+" listening and serving HTTP", "addr", addr)
	slog.Info(r.name + " starting...")

	r.server = &http.Server{
		Addr:    addr,
		Handler: engine,
	}

	go func() {
		if err := r.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			ReportStartError(r.name, err)
		}
	}()

	return nil
}

// Shutdown 优雅关闭（5s 超时）。
func (r *Runner) Shutdown() error {
	defer slog.Info(r.name + " stop")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := r.server.Shutdown(ctx); err != nil {
		return err
	}
	return nil
}
