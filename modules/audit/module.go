// Package audit Audit 领域模块：模块资产私有，
// 其他模块仅可经 facade.go 的只读接口消费；装配入口由 modules/modules.go 清单调用。
package audit

import (
	"context"

	"github.com/gin-gonic/gin"
	fwmod "github.com/gomooth/framework/module"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/modules/audit/adminapi"
	"server-api/modules/audit/consumer"
	"server-api/modules/audit/internal/middleware"
	sharedevents "server-api/shared/events"
)

// module 模块生命周期协议实现（私有；装配清单经 Module 消费其两个相位）。
type module struct{}

// Register 装配入口：登记面/任务/命令/消费者（由 modules/modules.go 清单调用）。
// 本函数运行于清单装配期（先于配置解析）——只登记闭包，不读配置不建资源；
// 一切求值延迟到闭包执行期（配置解析后）。
func (m *module) Register() {

	// 审计采集中间件（面级件，采集层 OrderCapture——外置于功能件，缓存命中
	// 请求也落审计行）：工厂在 adminport setup 闭包期执行（post-Boot）——创建
	// 并启动 writer、flush 进释放链（LIFO 最先释放、DB 仍开——关停落最后
	// 一批不丢）。工厂每进程执行一次（audit 仅注册 PortAdmin，仅 admin 端口
	// 运行的形态创建 writer）。enabled 每请求读（热开恢复采集）。
	registry.RegisterPortMiddleware(registry.PortAdmin, registry.OrderCapture, func() []gin.HandlerFunc {
		w := middleware.NewWriter()
		w.Start()
		global.RegisterRelease(w.Flush)
		return []gin.HandlerFunc{middleware.Middleware("admin", w.Record)}
	})

	// 管理端：挂载 audit 模块路由（门控闭包——enabled 启动态开启才挂载，
	// 缺省关=查询面 404）
	registry.RegisterRoutes(registry.PortAdmin, AdminAPIRegister)

	// NOTE: 新面登记加在此处之前

	// NOTE: 新任务登记加在此处之前

	// NOTE: 新命令登记加在此处之前

	// 消费者：领域审计事件落库（各模块 service 经 shared/audit.Emit 发出；登记
	// 声明 redis 引擎，运行期由 [consumer].engine 过滤接线，业务处理在面 consumer/）
	registry.RegisterConsumer(registry.Consumer{
		Engine: "redis",
		Topic:  sharedevents.TopicAuditDomain,
		Handle: mqhelper.BridgeHandler(consumer.DomainAuditHandler),
	})

	// NOTE: 新消费者登记加在此处之前

	registerMigration()
}

// AdminAPIRegister 管理端路由门控闭包（RegisterRoutes 登记目标）：enabled
// 启动态开启才挂载（求值在挂载闭包执行期即配置解析后——Register 期
// config 零值不可读；缺省关=查询面 404 不注册）。
func AdminAPIRegister(r *gin.Engine) {
	if config.Current().Server.Admin.Audit.Enabled {
		adminapi.Register(r)
	}
}

// Release 释放模块资源（当前无模块级资源）。
func (m *module) Release(ctx context.Context) error {
	return nil
}

// Module 模块生命周期实例（清单唯一消费；本行即编译期闭环点：缺任一方法编译失败）。
var Module fwmod.IModule = &module{}
