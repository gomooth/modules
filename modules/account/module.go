// Package account 用户·角色·权限领域模块：
// 一切用户资产（模型/DAO/缓存/枚举/错误码）归本模块私有，
// 其他模块仅可经 facade.go 的只读接口与角色常量消费。
package account

import (
	"context"
	"fmt"

	"github.com/gin-gonic/gin"
	fwmod "github.com/gomooth/framework/module"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/account/adminapi"
	accountmw "server-api/modules/account/internal/middleware"
	"server-api/modules/account/openapi"
	"server-api/modules/account/userapi"
	healthapi "server-api/shared/health/api"
)

// module 模块生命周期协议实现（私有；装配清单经 Module 消费其两个相位）。
type module struct{}

// Register 装配入口：登记三面路由、面级件、启动钩子（由 modules/modules.go 清单调用）。
func (m *module) Register() {
	// 面级件注册（B 波 spec D4）：HTTPCache 实现带模块依赖（JWTOption→
	// attr.NewRole，R1 挡平台层直挂），经 registry 注册、端口装配取挂——
	// 先于一切面路由注册，根除 gin Use 顺序脆弱性（挂载原在面壳，字母序
	// 先于本模块的面会静默丢缓存）
	registry.RegisterPortMiddleware(registry.PortUser, registry.OrderFeature, userFaceMiddleware)
	registry.RegisterPortMiddleware(registry.PortAdmin, registry.OrderFeature, adminFaceMiddleware)

	// 用户端端口：健康检查 + 用户端路由
	registry.RegisterRoutes(registry.PortUser, healthapi.Register)
	registry.RegisterRoutes(registry.PortUser, userapi.Register)

	// 管理端端口：健康检查 + 管理端路由（两端口为独立引擎，各自挂载健康检查）
	registry.RegisterRoutes(registry.PortAdmin, healthapi.Register)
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
}

// userFaceMiddleware 用户端面级中间件工厂（端口 HTTP 缓存，[server.user].cache
// 配置门控；enabled=false 返回 nil 不挂载——门控语义原样，仅挂载位置归位端口装配）。
func userFaceMiddleware() []gin.HandlerFunc {
	if cnf := config.Current().Server.User.Cache; cnf.Enabled {
		return []gin.HandlerFunc{accountmw.HTTPCache(cnf.Addr, cnf.Password, cnf.DB)}
	}
	return nil
}

// adminFaceMiddleware 管理端面级中间件工厂（[server.admin].cache 门控）。
func adminFaceMiddleware() []gin.HandlerFunc {
	if cnf := config.Current().Server.Admin.Cache; cnf.Enabled {
		return []gin.HandlerFunc{accountmw.HTTPCache(cnf.Addr, cnf.Password, cnf.DB)}
	}
	return nil
}

// dbPrecheck 启动期校验模块数据库连接可用（DAO 工厂不返回 error 的补偿防线）。
func dbPrecheck() error {
	if _, err := global.Database().Get(dbName()); err != nil {
		return fmt.Errorf("account module db connect %q unavailable: %w", dbName(), err)
	}
	return nil
}

// Release 释放模块资源（当前无模块级资源）。
func (m *module) Release(ctx context.Context) error {
	return nil
}

// Module 模块生命周期实例（清单唯一消费；本行即编译期闭环点：缺任一方法编译失败）。
var Module fwmod.IModule = &module{}
