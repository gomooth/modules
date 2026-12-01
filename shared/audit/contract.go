// Package audit 审计身份交接契约（纯契约包：零 gorm、零面、零依赖）。
//
// 模块→模块的数据交接契约：双向都有消费方（写侧 account guard 链尾、
// 读侧 audit 模块采集中间件），任何单侧持有都会构成 Go import 环
// （account 根包 import helper 装配 guard、audit 面又需 account facade 取
// guard）——双向契约放 shared 中立地，两侧只向下依赖。单向对外暴露才走
// facade 根包；本包确立的模板级模式：双向消费的跨模块数据契约归 shared。
package audit

// IdentityKey gin context 身份键（account guard 链尾写入、audit 采集中间件
// 后置读取——靠键约定传递，两侧共用本常量）。
const IdentityKey = "audit_identity"

// Identity 审计身份（guard 注入；未认证/登录端点为空值）。
type Identity struct {
	UserID  uint
	Account string
	Role    string
}
