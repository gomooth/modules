package user

import (
	httmodel "github.com/gomooth/pkg/http/httpmodel"
	"github.com/gomooth/xerror"
)

type PaginateRequest struct {
	httmodel.SearchRequest

	Account string `form:"account"`
}

type CreateRequest struct {
	Account   string  `json:"account"`
	Nickname  string  `json:"nickname"`
	AvatarURL string  `json:"avatarUrl"`
	Password  string  `json:"password"`
	Genres    []uint8 `json:"genres"`
}

func (in *CreateRequest) Validate() error {
	if len(in.Account) == 0 || len(in.Genres) == 0 {
		return xerror.New("帐号、类型 不能为空")
	}

	if len(in.Password) == 0 {
		return xerror.New("密码不能为空")
	}
	if len(in.Password) < 6 {
		return xerror.New("密码长度不能少于 6 位")
	}

	return nil
}

type ModifyRequest struct {
	Account   string  `json:"account"`
	Nickname  string  `json:"nickname"`
	AvatarURL string  `json:"avatarUrl"`
	Password  string  `json:"password"`
	Genres    []uint8 `json:"genres"`
	State     int8    `json:"state"`
}

func (in *ModifyRequest) Validate() error {
	if len(in.Account) == 0 {
		return xerror.New("帐号不能为空")
	}
	if in.State != 0 && in.State != 1 {
		return xerror.New("状态值不合法")
	}
	// 角色集必填：Modify 事务全删重建角色，缺省即清空——请求层先拒
	// （DAO 层同口径兜底，双防线）
	if len(in.Genres) == 0 {
		return xerror.New("角色不能为空")
	}
	// 密码可选（不修改不带）；非空时与建用户同口径 ≥6
	if len(in.Password) > 0 && len(in.Password) < 6 {
		return xerror.New("密码长度不能少于 6 位")
	}

	return nil
}
