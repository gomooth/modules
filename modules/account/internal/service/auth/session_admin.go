// session_admin.go 管理面会话差异件单点：密码登录链（service/admin/auth）与
// OIDC 免密链（service/admin/oidc，后续消费方）两个面段共用同一装配——差异件
// 只有一份活性源，消费方（面段包）经本包取用，禁止各自手工复制装配。住面无关
// 包是依赖方向的硬要求：能力包仅放行面段→面无关单向依赖（internal/archtest
// 守护测试 R3），面段包互不 import，差异件落任一面段即断另一面段的取用路。
package auth

import (
	"context"

	"server-api/internal/registry"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
)

// AdminSession 管理面会话差异件（多地登录 + 登录资格反转闸 + 软不踢旧）：
// 装配差异的唯一活性源是 registry 注入位（gate 与 stores），两处读到的是
// 同一份；装配漂移即测试红（admin/auth 的 TestAdminLoginGateInjection 钉
// 出厂等价基线）。差异件增改字段只动本处。
func AdminSession() *Session {
	return &Session{
		Face:           "admin",
		LoginAllowed:   AdminLoginAllowed,
		SessionStore:   helper.AdminStatefulStore,
		RefreshStore:   helper.RefreshAdminStatefulStore,
		KickOldRefresh: false,
		RotateMutex:    helper.RotateMutex("admin"),
	}
}

// AdminLoginAllowed 管理端登录资格闸：经 registry 注入位反转——未登记=出厂
// 判定「用户持有超管角色」（model.User.HasRole 查角色行）；
// 授权模块（如 RBAC）登记后各闸是登录资格的全部裁决、须全部通过（出厂判定
// 不再参与，细粒度授权由守卫角色段负责——两层职责分离）。gate 契约见
// registry.RegisterAdminLoginGate：fail-secure（查库失败按 false 折叠、不得
// panic）。OIDC 免密链（后续消费方）在 State 闸外复用同一裁决，与密码登录
// 完全同源。
func AdminLoginAllowed(ctx context.Context, user *model.VWUser) bool {
	gates := registry.AdminLoginGates()
	if len(gates) == 0 {
		return user.HasRole(uint8(attr.RoleSuper))
	}
	for _, gate := range gates {
		if !gate(ctx, user.ID) {
			return false
		}
	}
	return true
}
