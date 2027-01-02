// Package system 系统域模块（无表纯查询域）：开放面与系统管理面的系统能力族
// （服务器时间、版本信息等）。谱系：会长出业务/实体的开放能力立域（同 audit
// 先例——平台能力长成域）；纯机制横切（探活谱系）归 shared。无表无码零词条，
// 生长经 mooth gen-api（README 号段声明先行占段，联动骨架由 mooth 连带创建）。
package system

import (
	"context"

	fwmod "github.com/gomooth/framework/module"

	"server-api/internal/registry"
	"server-api/modules/system/adminapi"
	"server-api/modules/system/openapi"
)

// module 模块生命周期协议实现（私有；装配清单经 Module 消费其两个相位）。
type module struct{}

// Register 装配入口：登记开放面与管理端路由（由 modules/modules.go 清单调用）。
func (m *module) Register() {
	// 管理端
	registry.RegisterRoutes(registry.PortAdmin, adminapi.Register)

	// 三方开放面
	registry.RegisterRoutes(registry.PortOpenAPI, openapi.Register)

	// NOTE: 新面登记加在此处之前

	// NOTE: 新任务登记加在此处之前

	// NOTE: 新命令登记加在此处之前

	// NOTE: 新消费者登记加在此处之前

}

// Release 释放模块资源（当前无模块级资源）。
func (m *module) Release(ctx context.Context) error {
	return nil
}

// Module 模块生命周期实例（清单唯一消费；本行即编译期闭环点：缺任一方法编译失败）。
var Module fwmod.IModule = &module{}
