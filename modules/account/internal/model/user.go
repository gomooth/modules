package model

import (
	"time"

	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/modules/account/internal/attr"
)

type User struct {
	ID        uint           `gorm:"primaryKey"`
	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`

	CheckedGenre uint8       `gorm:"not null;comment:当前选择角色"`
	Account      string      `gorm:"not null;size:32;uniqueIndex;comment:账号"`
	Nickname     string      `gorm:"not null;size:32;default:'';comment:昵称"`
	Gender       attr.Gender `gorm:"not null;default:0;comment:性别"`
	AvatarURL    string      `gorm:"not null;size:128;default:'';comment:头像地址"`
	Password     string      `gorm:"not null;size:128;comment:密码"`
	State        int8        `gorm:"not null;default:0;comment:状态"`
	LastLoginAt  *time.Time
	LastLoginIP  string `gorm:"size:32;comment:最后登录IP"`
	LastDriverNo string `gorm:"not null;size:32;default:'';comment:最后登录设备号"`

	UserRoles []*UserRole `gorm:"foreignKey:UserID"`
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

func (u User) Genres() []int8 {
	res := []int8{
		int8(attr.RoleUser),
	}

	if u.UserRoles == nil || len(u.UserRoles) == 0 {
		return res
	}

	for _, role := range u.UserRoles {
		res = append(res, int8(role.Genre))
	}

	return res
}

func (u User) Roles() ([]httpcontext.IRole, []string, error) {
	if u.UserRoles == nil || len(u.UserRoles) == 0 {
		return nil, nil, xerror.New("user roles is empty")
	}

	roles := []httpcontext.IRole{
		attr.RoleUser,
	}
	titles := []string{
		attr.RoleUser.String(),
	}

	for _, role := range u.UserRoles {
		r, err := attr.NewRoleFromGenre(role.Genre)
		if nil != err {
			return nil, nil, err
		}
		roles = append(roles, r)
		titles = append(titles, r.String())
	}

	return roles, titles, nil
}

func (u User) CurrentRole() httpcontext.IRole {
	r, err := attr.NewRoleFromGenre(u.CheckedGenre)
	if nil == err {
		return r
	}

	return attr.RoleUser
}
