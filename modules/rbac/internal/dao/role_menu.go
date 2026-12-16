package dao

import (
	"context"

	"github.com/gomooth/framework/dbrepo"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/model"
)

// IRoleMenu 角色-菜单绑定（全量替换归角色授权合并写入，见 IRoleAuthorization）。
type IRoleMenu interface {
	Creates(ctx context.Context, rms []*model.RoleMenu) error
	DeleteByRole(ctx context.Context, roleID uint) error
}

type roleMenu struct {
	db  *gorm.DB
	dao dbrepo.IDAO[model.RoleMenu]
}

// NewRoleMenu 角色-菜单绑定访问工厂。
func NewRoleMenu() IRoleMenu {
	db, _ := global.Database().Get(DBName())
	d, _ := dbrepo.NewDAO[model.RoleMenu](db)
	return &roleMenu{db: db, dao: d}
}

func (u *roleMenu) Creates(ctx context.Context, rms []*model.RoleMenu) error {
	if len(rms) == 0 {
		return nil
	}
	if err := u.dao.Creates(ctx, rms); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *roleMenu) DeleteByRole(ctx context.Context, roleID uint) error {
	if err := u.db.WithContext(ctx).
		Where("role_id = ?", roleID).
		Delete(&model.RoleMenu{}).Error; err != nil {
		return wrapDBErr(err)
	}
	return nil
}
