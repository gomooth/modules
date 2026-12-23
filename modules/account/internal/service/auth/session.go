package auth

import (
	"context"

	"github.com/gomooth/pkg/http/jwt"

	"server-api/modules/account/internal/model"
)

// Session 面差异件上下文：user/admin 两面共用本包（面无关段）的归一
// 实现，面差异经 Session 注入、由面段薄包装构造。Service 恒空结构体
// （分层约定：无状态、差异件经参数显式传递）。装配例外：管理端差异件
// 因有两个面段消费方住面无关包（session_admin.go，AdminSession）；用户端
// 无第二消费者，不为对称提升。
type Session struct {
	// Face 面标识：写入 refresh token 的 face 扩展数据——跨面 refresh 在
	// 对端刷新点直接拒绝（不触发族吊销）。
	Face string // "user" | "admin"

	// LoginAllowed 登录资格闸：两面都以用户持有的角色行为准（model.User.HasRole
	// 查角色行）——user 面=未持有超管角色；admin 面=注入位反转闸
	// （registry.AdminLoginGates，未注入=持有超管角色判定）。
	LoginAllowed func(ctx context.Context, user *model.VWUser) bool

	// SessionStore stateful 会话 store 构造（端口键空间隔离：user DB10 /
	// admin DB11，勿直接共用构造器）。
	SessionStore func() (jwt.StatefulStore, error)

	// RefreshStore refresh token store 构造（stateless 双 token 形态，
	// jwt:refresh: 键空间）。
	RefreshStore func() (jwt.StatefulStore, error)

	// KickOldRefresh 软单端：登录签发前 Clean 旧 refresh（user 面 true——
	// 新登录踢旧设备；admin 面 false——多端并存）。仅登录路径执行，刷新
	// 轮换路径不 Clean（轮换原子性：先建新后删旧）。
	KickOldRefresh bool

	// RotateMutex per-user 轮换互斥（可选；nil=无互斥通道降级）：并发
	// 轮换（网络重试双发/窃取者与持有者并发）恰一胜出，败者 fail-secure
	// 拒绝（不族吊销——胜者新凭证无辜）。无锁时多槽面 Check→Save 窗口
	// 内并发会分叉出并存凭证谱系。
	RotateMutex func(ctx context.Context, userID uint) (release func(), acquired bool)
}
