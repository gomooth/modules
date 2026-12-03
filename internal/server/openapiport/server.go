// Package openapiport 三方开放面运行器（:8002，AppID + 签名鉴权）。
// 生命周期壳由 httpserver.Runner 承载；面级中间件（限流/请求缓存）随
// 端口装配（middleware.go 归位）。
package openapiport

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/framework/app"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/gomooth/xerror"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/httpserver"
	"server-api/internal/registry"
)

type server struct {
	runner *httpserver.Runner
}

// New 构造开放面运行器（中间件链与用户/管理端口不同：机器面——无
// CORS/XSS，有 TraceContext/Metrics，见 setupEngine）。
func New(_ context.Context) app.IApp {
	cnf := config.Current().Server.OpenAPI
	return &server{
		runner: httpserver.NewRunner(
			"openapi-port",
			registry.PortOpenAPI,
			cnf.Addr,
			setupEngine,
		),
	}
}

// setupEngine 开放面基础中间件链（机器面：无 CORS/XSS，有 TraceContext/Metrics；
// 顺序不要随意调整，形状锁见 setup_test.go）：
// Recovery → TraceContext → Metrics → HttpContext → [HttpLogger] →
// ipRateLimit → httpCache → registry 面级件（幂等键等带模块依赖件——
// 先于一切面路由注册挂载，gin Use 只覆盖后续路由，归位端口装配根除顺序脆弱性）。
// Recovery 为 httpserver 自研件（panic 落文件日志+trace_id，替代 gin.Recovery）。
func setupEngine(r *gin.Engine) {
	r.Use(httpserver.Recovery())
	r.Use(httpserver.TraceContext())
	r.Use(httpserver.Metrics("openapi"))
	r.Use(middleware.HttpContext())

	// 开启 http 日志
	if config.Current().App.Log.HttpLog && global.Log != nil {
		r.Use(middleware.HttpLogger(middleware.HttpLoggerOption{
			Logger:    global.Log,
			OnlyError: config.Current().App.Log.HttpLogOnlyError,
		}))
	}

	// 面级件（限流/请求缓存）——Redis 未启用时降级直通（clone 开箱
	// 零外部依赖），见 middleware.go
	r.Use(ipRateLimit())
	r.Use(httpCache())

	// 面级件（registry 注册的带模块依赖件——消费先例 userport/adminport；
	// openapi 面属 account：幂等键，词条渲染需 shared/lang 故走本通道）
	httpserver.MountPortMiddlewares(r, registry.PortOpenAPI)

	// 非调试模式下，启用发布模式（判定与 httpserver.Setup 统一）
	if global.Env().IsProd() && config.Current().App.Log.Level != "debug" {
		gin.SetMode(gin.ReleaseMode)
	}
}

func (s *server) Start(_ context.Context) error {
	return s.runner.Start()
}

func (s *server) Shutdown(_ context.Context) error {
	if err := s.runner.Shutdown(); err != nil {
		return xerror.Wrap(err, "openapi port server shutdown failed")
	}
	return nil
}
