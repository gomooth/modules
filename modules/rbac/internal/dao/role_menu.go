package dao

import (
	"context"

	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// IRoleMenu 角色-菜单绑定（全量替换语义，同 L1 绑定形态）。
type IRoleMenu interface {
	Creates(ctx context.Context, rms []*model.RoleMenu) error
	// ReplaceRoleMenus 角色-菜单全量替换（事务原子：存在性校验→差集三段式+复活）。
	ReplaceRoleMenus(ctx context.Context, roleID uint, menuIDs []uint) error
	DeleteByRole(ctx context.Context, roleID uint) error
	MenuIDsOfRole(ctx context.Context, roleID uint) ([]uint, error)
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

func (u *roleMenu) MenuIDsOfRole(ctx context.Context, roleID uint) ([]uint, error) {
	var ids []uint
	err := u.db.WithContext(ctx).
		Model(&model.RoleMenu{}).
		Where("role_id = ?", roleID).
		Pluck("menu_id", &ids).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}

// ReplaceRoleMenus 角色-菜单全量替换（事务原子）。
func (u *roleMenu) ReplaceRoleMenus(ctx context.Context, roleID uint, menuIDs []uint) error {
	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if dedup := uniqueIDs(menuIDs); len(dedup) > 0 {
			var cnt int64
			if err := tx.Model(&model.Menu{}).Where("id IN ?", dedup).Count(&cnt).Error; err != nil {
				return wrapDBErr(err)
			}
			if cnt != int64(len(dedup)) {
				return xerror.NewXCode(ecode.MenusNotFound)
			}
		}
		return replaceJoinRows(tx, roleID, "role_id", menuIDs,
			&model.RoleMenu{}, "menu_id",
			func(mid uint) any { return &model.RoleMenu{RoleID: roleID, MenuID: mid} })
	})
}
