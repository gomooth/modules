// Package modules 模块装配清单：本文件由 mooth 独占维护，
// 无人手工编辑；新增/删除模块 = mooth 重生成此清单。
package modules

import (
	fwmod "github.com/gomooth/framework/module"

	"server-api/internal/global"
	"server-api/modules/account"
	"server-api/modules/audit"
	"server-api/modules/example"
	"server-api/modules/rbac"
	"server-api/modules/system"
	sharedlang "server-api/shared/lang"
)

var all = []fwmod.IModule{
	account.Module,
	audit.Module,
	example.Module,
	rbac.Module,
	system.Module,
}

// RegisterAll 装配全部模块（Register 接线 + 模块级 Release 挂链：Release
// 时模块级先于设施级执行——模块收尾可能在 Release 里碰 DB/Redis）。
func RegisterAll() {
	for _, m := range all {
		m.Register()
		global.RegisterModuleRelease(m.Release)
	}

	// 平台级命令（shared 横切设施自带）
	sharedlang.RegisterCommands()
}
