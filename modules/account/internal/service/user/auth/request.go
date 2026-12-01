package auth

import (
	"github.com/gomooth/xerror"
)

type CreateTokenRequest struct {
	Account  string `json:"account"`
	Password string `json:"password"`
}

func (in *CreateTokenRequest) Validate() error {
	if len(in.Account) == 0 || len(in.Password) == 0 {
		return xerror.New("请填写正确的登录信息")
	}

	if len(in.Password) < 6 {
		return xerror.New("密码 错误")
	}

	return nil
}

type ChangePwdRequest struct {
	OldPassword string `json:"oldPassword"`
	NewPassword string `json:"newPassword"`
}

func (in *ChangePwdRequest) Validate() error {
	if len(in.OldPassword) == 0 {
		return xerror.New("原密码 不能为空")
	}
	if len(in.NewPassword) < 6 {
		return xerror.New("新密码 不能少于6个字符")
	}
	if in.NewPassword == in.OldPassword {
		return xerror.New("原密码 和 新密码 不能一致")
	}

	return nil
}

// CreateTokenRefreshRequest 刷新凭证请求
type CreateTokenRefreshRequest struct {
	RefreshToken string `json:"refreshToken"`
}

func (in *CreateTokenRefreshRequest) Validate() error {
	if len(in.RefreshToken) == 0 {
		return xerror.New("刷新凭证不能为空")
	}
	return nil
}
