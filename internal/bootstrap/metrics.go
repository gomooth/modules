package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gomooth/framework/app"

	"server-api/internal/httpserver"
)

// metricsServer Prometheus 指标出口服务（默认 127.0.0.1:6061，仅本机
// 可达；由 [app.metrics].enabled + prom_addr 门控——handler 来自
// telemetry.PromHandler，服务自定义 registry，不与业务端口混布）。
type metricsServer struct {
	addr    string
	handler http.Handler
	server  *http.Server
}

func newMetricsApp(addr string, handler http.Handler) app.IApp {
	return &metricsServer{addr: addr, handler: handler}
}

func (s *metricsServer) Start(_ context.Context) error {
	if s.addr == "" {
		s.addr = "127.0.0.1:6061"
	}

	s.server = &http.Server{Addr: s.addr, Handler: s.handler}

	go func() {
		if err := s.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			httpserver.ReportStartError("metrics", err)
		}
	}()

	slog.Info("metrics server listening", "addr", s.addr)
	return nil
}

func (s *metricsServer) Shutdown(_ context.Context) error {
	defer slog.Info("metrics server stop")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	return s.server.Shutdown(ctx)
}
