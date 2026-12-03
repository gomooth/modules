// Package auth 用户端会话链薄包装：归一实现住面无关包
// internal/service/auth，本包按用户端形态预绑定差异件，导出面与归一前
// 完全一致（controller 零改动）。
package auth

import (
	"context"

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

// sess 用户端差异件：单端登录（软单端踢旧 refresh）+ 登录闸「超管不登用户端」
// （以用户持有的角色行为准，与管理端闸同源判据 model.User.HasRole）。
func sess() *authsvc.Session {
	return &authsvc.Session{
		Face: "user",
		LoginAllowed: func(_ context.Context, user *model.VWUser) bool {
			return !user.HasRole(uint8(attr.RoleSuper))
		},
		SessionStore:   helper.UserStatefulStore,
		RefreshStore:   helper.RefreshUserStatefulStore,
		KickOldRefresh: true,
		RotateMutex:    helper.RotateMutex("user"),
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
