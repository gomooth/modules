package model

import (
	"slices"
	"time"

	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/modules/account/internal/attr"
)

type User struct {
	ID uint `gorm:"primaryKey"`

	CheckedGenre uint8       `gorm:"not null;comment:当前选择角色"`
	Account      string      `gorm:"not null;size:32;uniqueIndex;comment:账号"`
	Nickname     string      `gorm:"not null;size:32;default:'';comment:昵称"`
	Gender       attr.Gender `gorm:"not null;default:0;comment:性别"`
	AvatarURL    string      `gorm:"not null;size:128;default:'';comment:头像地址"`
	Email        string      `gorm:"not null;size:255;default:'';comment:邮箱"`
	Password     string      `gorm:"not null;size:128;comment:密码"`
	State        int8        `gorm:"not null;default:0;comment:状态"`
	LastLoginAt  *time.Time
	LastLoginIP  string `gorm:"size:32;comment:最后登录IP"`
	LastDriverNo string `gorm:"not null;size:32;default:'';comment:最后登录设备号"`

	UserRoles []*UserRole `gorm:"foreignKey:UserID"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

func (u User) HasPassword() bool {
	return len(u.Password) > 0
}

func (u User) StateText() string {
	switch u.State {
	case -1:
		return "禁用"
	case 0:
		return "未知"
	case 1:
		return "有效"
	default:
		return "未定义"
	}
}

// Genres 用户持有的角色 genre 集合（普通用户角色在前，其后为显式绑定的角色）。
func (u User) Genres() []int8 {
	return u.uniqueGenres()
}

// Roles 用户持有的角色与其名称（顺序同 Genres）。
func (u User) Roles() ([]httpcontext.IRole, []string, error) {
	if u.UserRoles == nil || len(u.UserRoles) == 0 {
		return nil, nil, xerror.New("user roles is empty")
	}

	roles := make([]httpcontext.IRole, 0, len(u.UserRoles)+1)
	titles := make([]string, 0, len(u.UserRoles)+1)
	for _, genre := range u.uniqueGenres() {
		r, err := attr.NewRoleFromGenre(uint8(genre))
		if nil != err {
			return nil, nil, err
		}
		roles = append(roles, r)
		titles = append(titles, r.String())
	}

	return roles, titles, nil
}

// uniqueGenres 每个账号恒有的普通用户角色在前，其后并入显式绑定的角色行；
// 同一 genre 只保留首次出现的一个（显式绑定了普通用户角色时与恒有角色重复）。
func (u User) uniqueGenres() []int8 {
	res := []int8{int8(attr.RoleUser)}
	for _, role := range u.UserRoles {
		genre := int8(role.Genre)
		if slices.Contains(res, genre) {
			continue
		}
		res = append(res, genre)
	}

	return res
}

// HasRole 用户是否持有指定角色：只查绑定的角色行，任一角色行的 genre 相等
// 即持有。普通用户角色恒有但未必有角色行——判它请用 Genres()。
func (u User) HasRole(genre uint8) bool {
	for _, role := range u.UserRoles {
		if role.Genre == genre {
			return true
		}
	}

	return false
}

// CurrentRole 当前选择角色（展示用，读单值字段）——登录资格不依据它，
// 判定用户持有哪些角色用 HasRole / Genres。
func (u User) CurrentRole() httpcontext.IRole {
	r, err := attr.NewRoleFromGenre(u.CheckedGenre)
	if nil == err {
		return r
	}

	return attr.RoleUser
}
