package auth

import (
	"context"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"

	"server-api/internal/registry"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/model"
)

// vwWithRole 内存构造带角色行的 VWUser（零基建）：登录资格闸只读 UserRoles
// 角色行（model.User.HasRole），不触库。
func vwWithRole(id uint, genre attr.Role) *model.VWUser {
	return &model.VWUser{User: model.User{ID: id, UserRoles: []*model.UserRole{
		{Genre: uint8(genre), UserID: id},
	}}}
}

// TestAdminSessionSingleton 管理面会话差异件单点：装配恒定（Face=admin、
// 软不踢旧、闸指针同源 AdminLoginAllowed——装配体散落复制即此处红）且
// 四构造器齐备。
func TestAdminSessionSingleton(t *testing.T) {
	s := AdminSession()
	assert.Equal(t, "admin", s.Face)
	assert.False(t, s.KickOldRefresh, "管理端多端并存，不踢旧")
	assert.NotNil(t, s.LoginAllowed, "登录资格闸须装配")
	assert.NotNil(t, s.SessionStore, "stateful 会话 store 构造须装配")
	assert.NotNil(t, s.RefreshStore, "refresh store 构造须装配")
	assert.NotNil(t, s.RotateMutex, "per-user 轮换互斥须装配")
	assert.Equal(t, reflect.ValueOf(AdminLoginAllowed).Pointer(),
		reflect.ValueOf(s.LoginAllowed).Pointer(),
		"闸须同源 AdminLoginAllowed（差异件唯一活性源）")
}

// TestAdminLoginAllowed 管理端登录资格闸：未注入=出厂判定「持有超管角色」
// （查角色行）；注入后各闸是登录资格的全部裁决、须全部通过（任一拒即拒）。
func TestAdminLoginAllowed(t *testing.T) {
	t.Cleanup(registry.ResetForTest)
	ctx := context.Background()

	// 未注入：出厂判定
	assert.True(t, AdminLoginAllowed(ctx, vwWithRole(101, attr.RoleSuper)), "持有超管角色行应放行")
	assert.False(t, AdminLoginAllowed(ctx, vwWithRole(102, attr.RoleUser)), "普通用户角色行应拒绝")

	// 注入两闸：全过才放行（出厂判定不叠加——普通用户经闸放行即证明）
	registry.RegisterAdminLoginGate(func(_ context.Context, _ uint) bool { return true })
	registry.RegisterAdminLoginGate(func(_ context.Context, _ uint) bool { return true })
	assert.True(t, AdminLoginAllowed(ctx, vwWithRole(103, attr.RoleUser)), "注入后各闸全过应放行")

	// 追加拒绝闸：任一拒即拒
	registry.RegisterAdminLoginGate(func(_ context.Context, _ uint) bool { return false })
	assert.False(t, AdminLoginAllowed(ctx, vwWithRole(104, attr.RoleSuper)), "任一闸拒即拒")
}
