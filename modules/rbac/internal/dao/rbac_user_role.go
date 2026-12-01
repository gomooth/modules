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

// IRbacUserRole 用户-角色绑定数据访问（全量替换语义+角色持有者扇出）。
type IRbacUserRole interface {
	Creates(ctx context.Context, urs []*model.RbacUserRole) error
	// ReplaceUserRoles 用户-角色全量替换（事务原子：存在性校验→差集三段式+复活）。
	ReplaceUserRoles(ctx context.Context, userID uint, roleIDs []uint) error
	// BindFirstOrCreate 幂等绑定（存在即跳过——种子语义）。
	BindFirstOrCreate(ctx context.Context, userID, roleID uint) error
	// DeleteByUser 清空用户的全部角色绑定（软删；PUT 全量替换的前半段）。
	DeleteByUser(ctx context.Context, userID uint) error
	// UserIDsOfRole 角色的全部持有者（权限缓存失效扇出）。
	UserIDsOfRole(ctx context.Context, roleID uint) ([]uint, error)
}

type rbacUserRole struct {
	db  *gorm.DB
	dao dbrepo.IDAO[model.RbacUserRole]
}

// NewRbacUserRole 用户-角色绑定访问工厂。
func NewRbacUserRole() IRbacUserRole {
	db, _ := global.Database().Get(DBName())
	d, _ := dbrepo.NewDAO[model.RbacUserRole](db)
	return &rbacUserRole{db: db, dao: d}
}

func (u *rbacUserRole) Creates(ctx context.Context, urs []*model.RbacUserRole) error {
	if len(urs) == 0 {
		return nil
	}
	if err := u.dao.Creates(ctx, urs); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

// BindFirstOrCreate 幂等绑定：已有（含软删行——种子不覆盖管理员
// 故意移除的绑定，即跳过不复活）即跳过；无则创建。
func (u *rbacUserRole) BindFirstOrCreate(ctx context.Context, userID, roleID uint) error {
	var cnt int64
	if err := u.db.WithContext(ctx).
		Unscoped().
		Model(&model.RbacUserRole{}).
		Where("user_id = ? AND role_id = ?", userID, roleID).
		Count(&cnt).Error; err != nil {
		return wrapDBErr(err)
	}
	if cnt > 0 {
		return nil
	}
	return wrapDBErr(u.db.WithContext(ctx).Create(&model.RbacUserRole{UserID: userID, RoleID: roleID}).Error)
}

func (u *rbacUserRole) DeleteByUser(ctx context.Context, userID uint) error {
	if err := u.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Delete(&model.RbacUserRole{}).Error; err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *rbacUserRole) UserIDsOfRole(ctx context.Context, roleID uint) ([]uint, error) {
	var ids []uint
	err := u.db.WithContext(ctx).
		Model(&model.RbacUserRole{}).
		Where("role_id = ?", roleID).
		Pluck("user_id", &ids).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}

// ReplaceUserRoles 用户-角色全量替换（事务原子）。
func (u *rbacUserRole) ReplaceUserRoles(ctx context.Context, userID uint, roleIDs []uint) error {
	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if dedup := uniqueIDs(roleIDs); len(dedup) > 0 {
			var cnt int64
			if err := tx.Model(&model.Role{}).Where("id IN ?", dedup).Count(&cnt).Error; err != nil {
				return wrapDBErr(err)
			}
			if cnt != int64(len(dedup)) {
				return xerror.NewXCode(ecode.RolesNotFound)
			}
		}
		return replaceJoinRows(tx, userID, "user_id", roleIDs,
			&model.RbacUserRole{}, "role_id",
			func(rid uint) any { return &model.RbacUserRole{UserID: userID, RoleID: rid} })
	})
}
