package audit

import (
	fwmod "github.com/gomooth/framework/module"
)

// 对其他模块的只读服务契约（模块唯一对外出口， 红线）：
// 其他模块只准 import 本模块根包；Facade 返回类型不得携带 gorm model。
// 本模块当前无对外契约（模块间协作走 facade 同步调用 + 共享 DB）。

// IFacade 跨模块只读契约：嵌入 fwmod.IFacade 家族封印基座；新增出口加在 NOTE 锚之前。
type IFacade interface {
	fwmod.IFacade

	// NOTE: 新增跨模块只读出口加在此处之前（范本：
	// AuditBriefs(ctx context.Context, ids ...int64) ([]AuditBrief, error)
	// ）

}

// Facade 模块对外唯一能力入口（零业务状态；测试替身唯一可换点，仅测试可赋值）。
var Facade IFacade = &facade{}

// facade 私有实现（嵌入家族基座）。
type facade struct{ fwmod.Facade }
