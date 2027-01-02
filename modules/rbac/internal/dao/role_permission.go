package dao

import (
	"context"

	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/model"
)

// IRolePermission 角色-权限关联数据访问（全量替换归角色授权合并写入，见
// IRoleAuthorization）。
type IRolePermission interface {
	Creates(ctx context.Context, rps []*model.RolePermission) error
	// DeleteByRole 清空角色的全部权限关联（软删）。
	DeleteByRole(ctx context.Context, roleID uint) error
	// PermissionIDsOfRole 角色当前的权限点 id 集（授权范围判定的现状集）。
	PermissionIDsOfRole(ctx context.Context, roleID uint) ([]uint, error)
}

type rolePermission struct {
	db  *gorm.DB
	dao dbrepo.IDAO[model.RolePermission]
}

// NewRolePermission 角色-权限关联访问工厂（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewRolePermission() IRolePermission {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &rolePermission{}
	}
	d, err := dbrepo.NewDAO[model.RolePermission](db)
	if err != nil {
		return &rolePermission{}
	}
	return &rolePermission{db: db, dao: d}
}

func (u *rolePermission) Creates(ctx context.Context, rps []*model.RolePermission) error {
	if u.dao == nil {
		return xerror.New("rbac dao.rolePermission: database connection " + DBName() + " unavailable")
	}
	if len(rps) == 0 {
		return nil
	}
	if err := u.dao.Creates(ctx, rps); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *rolePermission) DeleteByRole(ctx context.Context, roleID uint) error {
	if u.db == nil {
		return xerror.New("rbac dao.rolePermission: database connection " + DBName() + " unavailable")
	}
	if err := u.db.WithContext(ctx).
		Where("role_id = ?", roleID).
		Delete(&model.RolePermission{}).Error; err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *rolePermission) PermissionIDsOfRole(ctx context.Context, roleID uint) ([]uint, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.rolePermission: database connection " + DBName() + " unavailable")
	}
	return txPermissionIDsOfRole(u.db.WithContext(ctx), roleID)
}
