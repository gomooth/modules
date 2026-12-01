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

// IRolePermission 角色-权限关联数据访问（全量替换语义的原子块）。
type IRolePermission interface {
	Creates(ctx context.Context, rps []*model.RolePermission) error
	// ReplacePermissions 角色-权限全量替换（差集三段式+复活——事务原子：
	// 存在性校验→删差→增差（软删行复活）；不存在即回滚零变更）。
	ReplacePermissions(ctx context.Context, roleID uint, permissionIDs []uint) error
	// DeleteByRole 清空角色的全部权限关联（软删；PUT 全量替换的前半段）。
	DeleteByRole(ctx context.Context, roleID uint) error
	// PermissionIDsOfRole 角色当前的权限点 id 集（PUT 替换的差集计算用）。
	PermissionIDsOfRole(ctx context.Context, roleID uint) ([]uint, error)
}

type rolePermission struct {
	db  *gorm.DB
	dao dbrepo.IDAO[model.RolePermission]
}

// NewRolePermission 角色-权限关联访问工厂。
func NewRolePermission() IRolePermission {
	db, _ := global.Database().Get(DBName())
	d, _ := dbrepo.NewDAO[model.RolePermission](db)
	return &rolePermission{db: db, dao: d}
}

func (u *rolePermission) Creates(ctx context.Context, rps []*model.RolePermission) error {
	if len(rps) == 0 {
		return nil
	}
	if err := u.dao.Creates(ctx, rps); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *rolePermission) DeleteByRole(ctx context.Context, roleID uint) error {
	if err := u.db.WithContext(ctx).
		Where("role_id = ?", roleID).
		Delete(&model.RolePermission{}).Error; err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *rolePermission) PermissionIDsOfRole(ctx context.Context, roleID uint) ([]uint, error) {
	var ids []uint
	err := u.db.WithContext(ctx).
		Model(&model.RolePermission{}).
		Where("role_id = ?", roleID).
		Pluck("permission_id", &ids).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}

// ReplacePermissions 角色-权限全量替换（事务原子）。
func (u *rolePermission) ReplacePermissions(ctx context.Context, roleID uint, permissionIDs []uint) error {
	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if dedup := uniqueIDs(permissionIDs); len(dedup) > 0 {
			var cnt int64
			if err := tx.Model(&model.Permission{}).Where("id IN ?", dedup).Count(&cnt).Error; err != nil {
				return wrapDBErr(err)
			}
			if cnt != int64(len(dedup)) {
				return xerror.NewXCode(ecode.PermissionsNotFound)
			}
		}
		return replaceJoinRows(tx, roleID, "role_id", permissionIDs,
			&model.RolePermission{}, "permission_id",
			func(pid uint) any { return &model.RolePermission{RoleID: roleID, PermissionID: pid} })
	})
}
