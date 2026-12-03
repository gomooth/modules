// Package auth 管理端会话链薄包装：归一实现住面无关包
// internal/service/auth，本包按管理端形态预绑定差异件，导出面与归一前
// 完全一致（controller 零改动）。
package auth

import (
	"context"

	"server-api/internal/registry"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
	authsvc "server-api/modules/account/internal/service/auth"
)

type (
	CreateTokenRequest        = authsvc.CreateTokenRequest
	ChangePwdRequest          = authsvc.ChangePwdRequest
	CreateTokenRefreshRequest = authsvc.CreateTokenRefreshRequest
	TokenEntity               = authsvc.TokenEntity
	ProfileEntity             = authsvc.ProfileEntity
	LoginOption               = authsvc.LoginOption
)

var (
	WithClientIP  = authsvc.WithClientIP
	WithUserAgent = authsvc.WithUserAgent
	WithReferer   = authsvc.WithReferer
	WithUTMHeader = authsvc.WithUTMHeader
)

// adminLoginAllowed 管理端登录资格闸：经 registry 注入位反转——未注入=出厂
// 判定「用户持有超管角色」（model.User.HasRole 查角色行，与用户端闸同源；
// 单值字段仅记「当前选择角色」、不保证与角色行同步，不能作资格依据）；
// 授权模块（如 RBAC）登记后各闸是登录资格的全部裁决、须全部通过（出厂判定不再参与，
// 细粒度授权由守卫角色段负责——两层职责分离）。gate 契约见
// registry.RegisterAdminLoginGate：fail-secure（查库失败按 false 折叠、不得
// panic）。
func adminLoginAllowed(ctx context.Context, user *model.VWUser) bool {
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

// sess 管理端差异件：多地登录（多端并存，不踢旧）+ 登录资格反转闸。
func sess() *authsvc.Session {
	return &authsvc.Session{
		Face:           "admin",
		LoginAllowed:   adminLoginAllowed,
		SessionStore:   helper.AdminStatefulStore,
		RefreshStore:   helper.RefreshAdminStatefulStore,
		KickOldRefresh: false,
		RotateMutex:    helper.RotateMutex("admin"),
	}
}

type Service struct{}

func (s *Service) Login(ctx context.Context, in *CreateTokenRequest, opts ...LoginOption) (*TokenEntity, error) {
	return new(authsvc.Service).Login(ctx, sess(), in, opts...)
}

func (s *Service) Logout(ctx context.Context) error {
	return new(authsvc.Service).Logout(ctx, sess())
}

func (s *Service) ChangePwd(ctx context.Context, in *ChangePwdRequest) error {
	return new(authsvc.Service).ChangePwd(ctx, sess(), in)
}

func (s *Service) RefreshToken(ctx context.Context, in *CreateTokenRefreshRequest) (*TokenEntity, error) {
	return new(authsvc.Service).RefreshToken(ctx, sess(), in)
}
