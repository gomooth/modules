// Package audit 审计契约包（零 gorm、零面、零模块 import）。
//
// 模块→模块的数据交接契约：双向都有消费方（写侧 account guard 链尾、
// 读侧 audit 模块采集中间件），任何单侧持有都会构成 Go import 环
// （account 根包 import helper 装配 guard、audit 面又需 account facade 取
// guard）——双向契约放 shared 中立地，两侧只向下依赖。单向对外暴露才走
// facade 根包；本包确立的模板级模式：双向消费的跨模块数据契约归 shared。
// 领域审计事件（event.go）沿用同一落位：发送方是各业务模块，消费方是 audit 模块。
package audit

import "context"

// IdentityKey gin context 身份键（account guard 链尾写入、audit 采集中间件
// 后置读取——靠键约定传递，两侧共用本常量）。
const IdentityKey = "audit_identity"

// Identity 审计身份（guard 注入；未认证/登录端点为空值）。
type Identity struct {
	UserID  uint
	Account string
	Role    string
}

// Actor 领域审计的操作者：account guard 链尾注入请求 ctx，业务代码在请求内经
// ActorFrom 读取（或由 Emit 缺省补全进事件）。与 Identity 分工：Identity 供
// audit 采集中间件后置读取 gin context，Actor 随 ctx 流入 service 层。
type Actor struct {
	UserID  uint
	Account string
	IP      string
}

// actorKey ctx 键（私有类型，不与其它 ctx 值撞键）。
type actorKey struct{}

// WithActor 把操作者注入 ctx（返回派生 ctx，入参不被修改）。
func WithActor(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

// ActorFrom 读取 ctx 中的操作者；未注入返回零值与 false。
func ActorFrom(ctx context.Context) (Actor, bool) {
	a, ok := ctx.Value(actorKey{}).(Actor)
	return a, ok
}
