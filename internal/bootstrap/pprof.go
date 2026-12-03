package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"time"

	"github.com/gomooth/framework/app"

	"server-api/internal/httpserver"
)

// newPProfMux 构建 pprof 服务路由（含 Go 1.27 goroutineleak profile 端点）。
func newPProfMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	// 其余具名 profile（goroutine/heap/mutex/goroutineleak...）经 pprof.Index 派发
	return mux
}

// pprofServer pprof 调试服务（默认 127.0.0.1:6060，仅本机可达；
// 由 [app].pprof_enabled 开关控制，生产环境默认关闭——运维决策）。
type pprofServer struct {
	addr   string
	server *http.Server
}

func newPProfApp(addr string) app.IApp {
	return &pprofServer{addr: addr}
}

func (s *pprofServer) Start(_ context.Context) error {
	if s.addr == "" {
		s.addr = "127.0.0.1:6060"
	}

	s.server = &http.Server{Addr: s.addr, Handler: newPProfMux(), ReadHeaderTimeout: 10 * time.Second}

	// 同步绑定（与端口运行器同构）：失败属启动期错误当场返回
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("pprof listen %s failed: %w", s.addr, err)
	}

	go func() {
		if err := s.server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			httpserver.ReportStartError("pprof", err)
		}
	}()

	slog.Info("pprof server listening", "addr", s.addr)
	return nil
}

func (s *pprofServer) Shutdown(_ context.Context) error {
	defer slog.Info("pprof server stop")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	return s.server.Shutdown(ctx)
}
