package user

import (
	"net/url"
	"strings"

	httmodel "github.com/gomooth/pkg/http/httpmodel"
	"github.com/gomooth/xerror"

	"server-api/modules/account/internal/attr"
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

	if err := validateGenres(in.Genres); err != nil {
		return err
	}

	return validateAvatarURL(in.AvatarURL)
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
	// 角色集必填：角色按目标集差集同步，空集直通即清空该用户的全部角色
	// ——请求层先拒（DAO 入口同口径兜底，双防线）
	if len(in.Genres) == 0 {
		return xerror.New("角色不能为空")
	}
	// 密码可选（不修改不带）；非空时与建用户同口径 ≥6
	if len(in.Password) > 0 && len(in.Password) < 6 {
		return xerror.New("密码长度不能少于 6 位")
	}

	if err := validateGenres(in.Genres); err != nil {
		return err
	}

	return validateAvatarURL(in.AvatarURL)
}

// validateGenres 角色值域校验：每个值都须是已定义的角色——枚举外的值入库后
// 该账号登录即报错。重复值合法，由数据层按集合处理。
func validateGenres(genres []uint8) error {
	for _, genre := range genres {
		if _, err := attr.NewRoleFromGenre(genre); err != nil {
			return xerror.New("角色值不合法")
		}
	}

	return nil
}

// validateAvatarURL 头像地址只接受站内路径与 http(s) 地址：脚本协议地址
// （javascript:、data: 等）入库后，前端把它放进链接或图片地址即执行。
// 站内路径以 / 开头，但第二个字符是 / 或 \ 的不算——浏览器把 http(s) 这类
// 特殊 scheme 下的反斜杠当斜杠，//host 与 /\host 都按协议相对地址解析、
// 指向他站。含 ASCII 控制字符（< 0x20 与 0x7f）的地址一律拒绝——浏览器
// 解析前会剔除其中的 TAB/CR/LF，/<TAB>/host 同样即 //host。
func validateAvatarURL(raw string) error {
	if strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return xerror.New("头像地址不合法")
	}

	if raw == "" {
		return nil
	}

	if strings.HasPrefix(raw, "/") {
		if len(raw) == 1 || (raw[1] != '/' && raw[1] != '\\') {
			return nil
		}
	} else if u, err := url.Parse(raw); err == nil && u.Host != "" {
		scheme := strings.ToLower(u.Scheme)
		if scheme == "http" || scheme == "https" {
			return nil
		}
	}

	return xerror.New("头像地址不合法")
}
