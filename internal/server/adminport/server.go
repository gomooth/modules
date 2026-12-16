// Package adminport 管理端端口运行器（:8001，面向管理后台，JWT 鉴权独立、
// 会话键空间与用户端隔离）。生命周期壳由 httpserver.Runner 承载。
package adminport

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/framework/app"
	"github.com/gomooth/xerror"

	"server-api/internal/config"
	"server-api/internal/httpserver"
	"server-api/internal/registry"
)

type server struct {
	runner *httpserver.Runner
}

// New 构造管理端端口运行器。
func New(_ context.Context) app.IApp {
	cnf := config.Current().Server.Admin
	return &server{
		runner: httpserver.NewRunner(
			"admin-port",
			registry.PortAdmin,
			cnf.Addr,
			func(r *gin.Engine) {
				httpserver.Setup(r, "admin")
				// 面级件经 registry 注册、端口装配取挂（按（order, 注册序）稳定
				// 排序）：审计采集件 OrderCapture 先于功能件（公开路由 HTTP 缓存
				// OrderFeature）——采集外置，缓存命中请求也落审计行
				httpserver.MountPortMiddlewares(r, registry.PortAdmin)
			},
			config.Current().ShutdownTimeout(),
		),
	}
}

func (s *server) Start(_ context.Context) error {
	return s.runner.Start()
}

func (s *server) Shutdown(_ context.Context) error {
	if err := s.runner.Shutdown(); err != nil {
		return xerror.Wrap(err, "admin port server shutdown failed")
	}
	return nil
}
