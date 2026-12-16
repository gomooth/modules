// Package userport 用户端端口运行器（:8000，面向登录用户，JWT 鉴权独立）。
// 生命周期壳由 httpserver.Runner 承载，本包只注入端口差异（配置与基础链）。
package userport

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

// New 构造用户端端口运行器。
func New(_ context.Context) app.IApp {
	cnf := config.Current().Server.User
	return &server{
		runner: httpserver.NewRunner(
			"user-port",
			registry.PortUser,
			cnf.Addr,
			func(r *gin.Engine) {
				httpserver.Setup(r, "user")
				// 面级件（公开路由 HTTP 缓存等带模块依赖件）经 registry 注册、
				// 端口装配取挂——必须先于 Runner 的 Routes 挂载循环（gin Use 顺序即覆盖面）
				httpserver.MountPortMiddlewares(r, registry.PortUser)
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
		return xerror.Wrap(err, "user port server shutdown failed")
	}
	return nil
}
