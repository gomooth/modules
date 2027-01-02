package dao

import (
	"context"

	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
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

// NewRoleMenu 角色-菜单绑定访问工厂（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewRoleMenu() IRoleMenu {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &roleMenu{}
	}
	d, err := dbrepo.NewDAO[model.RoleMenu](db)
	if err != nil {
		return &roleMenu{}
	}
	return &roleMenu{db: db, dao: d}
}

func (u *roleMenu) Creates(ctx context.Context, rms []*model.RoleMenu) error {
	if u.dao == nil {
		return xerror.New("rbac dao.roleMenu: database connection " + DBName() + " unavailable")
	}
	if len(rms) == 0 {
		return nil
	}
	if err := u.dao.Creates(ctx, rms); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *roleMenu) DeleteByRole(ctx context.Context, roleID uint) error {
	if u.db == nil {
		return xerror.New("rbac dao.roleMenu: database connection " + DBName() + " unavailable")
	}
	if err := u.db.WithContext(ctx).
		Where("role_id = ?", roleID).
		Delete(&model.RoleMenu{}).Error; err != nil {
		return wrapDBErr(err)
	}
	return nil
}
