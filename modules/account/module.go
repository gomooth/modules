// Package account 用户·角色·权限领域模块：
// 一切用户资产（模型/DAO/缓存/枚举/错误码）归本模块私有，
// 其他模块仅可经 facade.go 的只读接口与角色常量消费。
package account

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	fwmod "github.com/gomooth/framework/module"
	pkgmw "github.com/gomooth/pkg/http/middleware"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/account/adminapi"
	"server-api/modules/account/internal/cache"
	"server-api/modules/account/internal/helper"
	accountmw "server-api/modules/account/internal/middleware"
	"server-api/modules/account/openapi"
	"server-api/modules/account/userapi"
)

// module 模块生命周期协议实现（私有；装配清单经 Module 消费其两个相位）。
type module struct{}

// Register 装配入口：登记三面路由、面级件、启动钩子（由 modules/modules.go 清单调用）。
func (m *module) Register() {
	// 面级件注册（经 registry 登记、端口装配取挂——先于一切面路由注册）：
	// 公开路由 HTTP 缓存（引擎级匿名件）；受保护路由的缓存件不在此登记——挂在鉴权守卫链尾
	registry.RegisterPortMiddleware(registry.PortUser, registry.OrderFeature, userPublicCacheMiddleware)
	registry.RegisterPortMiddleware(registry.PortAdmin, registry.OrderFeature, adminPublicCacheMiddleware)

	// 开放面幂等键面级件（渲染经模块 helper 词条翻译——平台端口不得
	// import shared/lang，带依赖件走 registry 通道）
	registry.RegisterPortMiddleware(registry.PortOpenAPI, registry.OrderFeature, openapiFaceMiddleware)

	// 模块私有段声明式结构体登记（先于一切面路由注册——面壳挂载期读门控）
	registerModuleConfig()

	// 用户端端口路由（端口探针归装配层注册，cmd/server 统一登记三端口）
	registry.RegisterRoutes(registry.PortUser, userapi.Register)

	// 管理端端口路由
	registry.RegisterRoutes(registry.PortAdmin, adminapi.Register)

	// 三方开放面
	registry.RegisterRoutes(registry.PortOpenAPI, openapi.Register)

	// 迁移钩子：表所有权归模块（DDL 权威 = 操作模型，单一定义）
	registerMigration()

	// 启动钩子：数据库连接预检（ ——DAO 工厂吞错的启动期防线，
	// 连接配置错在启动期报明确错误，而非潜伏到首个请求 nil panic）
	registry.RegisterBootHook(func(ctx context.Context) error {
		if err := dbPrecheck(); err != nil {
			return err
		}
		return SeedAdmin(global.Config().App.Admin.Account, global.Config().App.Admin.Password)
	})

	// 三方应用缓存失效（OpenAPP 缓存 TTL 1h 且无失效钩子——DB 手改
	// 三方应用后跑命令清缓存即刻生效，先例 lang:reload）
	registry.RegisterCommand(registry.Command{
		Name: "openapp:reload",
		Run:  reloadOpenAPPCache,
	})

	// NOTE: 新命令登记加在此处之前

}

// registerModuleConfig 登记 account 模块私有段的声明式结构体（[modules.account]
// 段解码进 helper.ModuleConfig）：声明后段内未声明键解析时告警、不再收进
// Extras；登记为进程级、同名同类型重复登记幂等（Register 复跑/-count=2 安全）。
func registerModuleConfig() {
	config.RegisterModuleConfig[helper.ModuleConfig]("account")
}

// reloadOpenAPPCache 清三方应用缓存（幂等无状态，无需并发锁）。
func reloadOpenAPPCache(ctx context.Context, _ map[string]string) error {
	if err := cache.NewOpenAPP().ClearAll(ctx); err != nil {
		return fmt.Errorf("openapp reload: clear cache failed: %w", err)
	}
	slog.InfoContext(ctx, "openapi app cache cleared")
	return nil
}

// userPublicCacheMiddleware 用户端公开路由 HTTP 缓存工厂（启用且存在公开规则时挂载）。
func userPublicCacheMiddleware() []gin.HandlerFunc {
	if h, ok := accountmw.HTTPCacheForPublic("user", config.Current().Server.User.Cache); ok {
		return []gin.HandlerFunc{h}
	}
	return nil
}

// adminPublicCacheMiddleware 管理端公开路由 HTTP 缓存工厂（启用且存在公开规则时挂载）。
func adminPublicCacheMiddleware() []gin.HandlerFunc {
	if h, ok := accountmw.HTTPCacheForPublic("admin", config.Current().Server.Admin.Cache); ok {
		return []gin.HandlerFunc{h}
	}
	return nil
}

// openapiFaceMiddleware 开放面幂等键面级中间件工厂（[server.openapi].idempotency
// 门控）。机制件来自 pkg（判重/回放/指纹冲突），渲染经模块 helper（词条翻译——
// 平台端口不得 import shared/lang，故带依赖件走 registry 注册通道）。
// Redis 未启用 → nil 不挂载（组件降级先例 userPublicCacheMiddleware）；
// enabled 每请求读（热更关停即直通）；window 挂载期定值（未配置（0）取
// 集中缺省 24h，经 IdempotencyWindowOrDefault）。
func openapiFaceMiddleware() []gin.HandlerFunc {
	client, err := global.Redis().Get(global.RedisDefault)
	if err != nil {
		slog.Warn("openapi idempotency middleware disabled: redis unavailable", "err", err)
		return nil
	}

	window := config.Current().IdempotencyWindowOrDefault()

	idem := pkgmw.Idempotency(client,
		pkgmw.WithIdempotencyWindow(window),
		// 跳过集：鉴权失败（401）+ 瞬时服务端错误（5xx 常见码）——
		// 瞬时 500 不入缓存，同键重试可重新执行业务而非回放错误整窗
		pkgmw.WithIdempotencySkipStatus(http.StatusUnauthorized,
			http.StatusInternalServerError, http.StatusBadGateway,
			http.StatusServiceUnavailable, http.StatusGatewayTimeout),
		pkgmw.WithIdempotencyResponder(func(c *gin.Context, err error) {
			helper.NewResponse(c, true).WithError(err)
		}),
	)

	return []gin.HandlerFunc{func(c *gin.Context) {
		if !config.Current().Server.OpenAPI.Idempotency.Enabled {
			c.Next()
			return
		}
		idem(c)
	}}
}

// dbPrecheck 启动期校验模块数据库连接可用（DAO 工厂不返回 error 的补偿防线）。
func dbPrecheck() error {
	if _, err := global.Database().Get(dbName()); err != nil {
		return fmt.Errorf("account module db connect %q unavailable: %w", dbName(), err)
	}
	return nil
}

// Release 释放模块资源：关闭各端口的 HTTP 缓存 Redis 客户端（按端口惰性建连、
// 进程内复用，须随停机关闭；释放后再有请求会重新建连）。
func (m *module) Release(ctx context.Context) error {
	return accountmw.CloseHTTPCache()
}

// Module 模块生命周期实例（清单唯一消费；本行即编译期闭环点：缺任一方法编译失败）。
var Module fwmod.IModule = &module{}
