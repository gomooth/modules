package dao

import (
	"context"

	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/model"
)

// IRoleDepartment 角色自定义部门集（scope 策略 4 配套）。
type IRoleDepartment interface {
	Creates(ctx context.Context, rds []*model.RoleDepartment) error
	DeleteByRole(ctx context.Context, roleID uint) error
	DepartmentIDsOfRole(ctx context.Context, roleID uint) ([]uint, error)
	// DepartmentIDsOfUser 用户全部启用角色的自定义集并集（scope 解析用）。
	DepartmentIDsOfUser(ctx context.Context, userID uint) ([]uint, error)
}

type roleDepartment struct {
	db  *gorm.DB
	dao dbrepo.IDAO[model.RoleDepartment]
}

// NewRoleDepartment 角色部门集访问工厂（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewRoleDepartment() IRoleDepartment {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &roleDepartment{}
	}
	d, err := dbrepo.NewDAO[model.RoleDepartment](db)
	if err != nil {
		return &roleDepartment{}
	}
	return &roleDepartment{db: db, dao: d}
}

func (u *roleDepartment) Creates(ctx context.Context, rds []*model.RoleDepartment) error {
	if u.dao == nil {
		return xerror.New("rbac dao.roleDepartment: database connection " + DBName() + " unavailable")
	}
	if len(rds) == 0 {
		return nil
	}
	if err := u.dao.Creates(ctx, rds); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *roleDepartment) DeleteByRole(ctx context.Context, roleID uint) error {
	if u.db == nil {
		return xerror.New("rbac dao.roleDepartment: database connection " + DBName() + " unavailable")
	}
	if err := u.db.WithContext(ctx).
		Where("role_id = ?", roleID).
		Delete(&model.RoleDepartment{}).Error; err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *roleDepartment) DepartmentIDsOfRole(ctx context.Context, roleID uint) ([]uint, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.roleDepartment: database connection " + DBName() + " unavailable")
	}
	var ids []uint
	err := u.db.WithContext(ctx).
		Model(&model.RoleDepartment{}).
		Where("role_id = ?", roleID).
		Pluck("department_id", &ids).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}

// DepartmentIDsOfUser 用户启用角色（含策略=自定义的角色）的自定义集并集。
func (u *roleDepartment) DepartmentIDsOfUser(ctx context.Context, userID uint) ([]uint, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.roleDepartment: database connection " + DBName() + " unavailable")
	}
	var ids []uint
	err := u.db.WithContext(ctx).
		Model(&model.RoleDepartment{}).
		Distinct().
		Joins("JOIN rbac_user_roles rur ON rur.role_id = role_departments.role_id AND rur.deleted_at IS NULL").
		Joins("JOIN roles r ON r.id = rur.role_id AND r.state = 1 AND r.deleted_at IS NULL").
		Where("rur.user_id = ? AND role_departments.deleted_at IS NULL", userID).
		Pluck("department_id", &ids).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}
