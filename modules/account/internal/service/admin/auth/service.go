// Package auth 管理端会话链薄包装：归一实现住面无关包
// internal/service/auth，本包转取管理端差异件（装配单点
// authsvc.AdminSession），导出面与归一前完全一致（controller 零改动）。
package auth

import (
	"context"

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

// sess 管理端差异件：多地登录（多端并存，不踢旧）+ 登录资格反转闸——
// 装配单点在面无关包 auth.AdminSession（session_admin.go），本包只转取。
func sess() *authsvc.Session {
	return authsvc.AdminSession()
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
