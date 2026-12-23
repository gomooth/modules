package user

import (
	"net/mail"
	"net/url"
	"strings"

	httmodel "github.com/gomooth/pkg/http/httpmodel"
	"github.com/gomooth/xerror"

	"server-api/modules/account/internal/attr"
	moecode "server-api/modules/account/internal/ecode"
)

type PaginateRequest struct {
	httmodel.SearchRequest `tstype:"-,extends"`

	Account string `form:"account" json:"account,omitempty"`
	Keyword string `form:"keyword" json:"keyword,omitempty"` // 账号/昵称/邮箱 三列模糊
}

type CreateRequest struct {
	Account   string `json:"account"`
	Nickname  string `json:"nickname,omitempty"`
	AvatarURL string `json:"avatarUrl,omitempty"`
	Email     string `json:"email,omitempty"`
	Password  string `json:"password"`
	Genres    []int8 `json:"genres"` // 角色集必须 []int8：[]uint8 即 []byte，encoding/json 按 base64 字符串序列化，与实体/DAO 的 []int8 相悖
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

	if err := validateAvatarURL(in.AvatarURL); err != nil {
		return err
	}

	return validateEmail(in.Email)
}

type ModifyRequest struct {
	Account   string  `json:"account"`
	Nickname  string  `json:"nickname,omitempty"`
	AvatarURL string  `json:"avatarUrl,omitempty"`
	Email     *string `json:"email,omitempty"` // nil=不改、""=清空、非空=覆盖
	Password  string  `json:"password,omitempty"`
	Genres    []int8  `json:"genres"` // 角色集必须 []int8：[]uint8 即 []byte，encoding/json 按 base64 字符串序列化，与实体/DAO 的 []int8 相悖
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

	if err := validateAvatarURL(in.AvatarURL); err != nil {
		return err
	}

	if in.Email != nil {
		return validateEmail(*in.Email)
	}

	return nil
}

// validateGenres 角色值域校验：每个值都须是已定义的角色——枚举外的值入库后
// 该账号登录即报错。重复值合法，由数据层按集合处理。
func validateGenres(genres []int8) error {
	for _, genre := range genres {
		if _, err := attr.NewRoleFromGenre(uint8(genre)); err != nil {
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

// maxEmailLength 与 users.email 列宽（size:255）同口径。
const maxEmailLength = 255

// validateEmail 可选邮箱校验：空串放行（未填写/清空语义）；超长或格式非法
// 拒绝。mail.ParseAddress 接受带显示名（Tom <a@b.com>）与首尾空白的形态
// ——解析出的 addr.Address 与原串全等才算裸地址，不一致即拒绝。
func validateEmail(email string) error {
	if len(email) == 0 {
		return nil
	}

	if len(email) > maxEmailLength {
		return xerror.NewXCode(moecode.UserEmailInvalid)
	}

	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return xerror.NewXCode(moecode.UserEmailInvalid)
	}

	return nil
}
