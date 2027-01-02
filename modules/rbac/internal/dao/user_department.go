package dao

import (
	"context"

	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// IUserDepartment 用户-部门绑定（含 join 部门实体查询——scope 解析数据源）。
type IUserDepartment interface {
	Creates(ctx context.Context, uds []*model.UserDepartment) error
	DeleteByUser(ctx context.Context, userID uint) error
	// DepartmentsOfUser 用户绑定的部门实体（join departments；scope 解析用）。
	DepartmentsOfUser(ctx context.Context, userID uint) ([]model.Department, error)
	// PrimaryDepartmentOfUser 主部门（无绑定返回 nil 非错误）。
	PrimaryDepartmentOfUser(ctx context.Context, userID uint) (*model.Department, error)
	// RowsOfUser 绑定行列表（含 isPrimary 标记——绑定管理面回显）。
	RowsOfUser(ctx context.Context, userID uint) ([]model.UserDepartment, error)
	// ReplaceUserDepartments 用户-部门全量替换（事务原子：存在性校验→差集
	// 三段式+复活+主标记更新）。
	ReplaceUserDepartments(ctx context.Context, userID uint, rows []*model.UserDepartment) error
}

type userDepartment struct {
	db  *gorm.DB
	dao dbrepo.IDAO[model.UserDepartment]
}

// NewUserDepartment 用户-部门绑定访问工厂（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewUserDepartment() IUserDepartment {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &userDepartment{}
	}
	d, err := dbrepo.NewDAO[model.UserDepartment](db)
	if err != nil {
		return &userDepartment{}
	}
	return &userDepartment{db: db, dao: d}
}

func (u *userDepartment) Creates(ctx context.Context, uds []*model.UserDepartment) error {
	if u.dao == nil {
		return xerror.New("rbac dao.userDepartment: database connection " + DBName() + " unavailable")
	}
	if len(uds) == 0 {
		return nil
	}
	if err := u.dao.Creates(ctx, uds); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *userDepartment) DeleteByUser(ctx context.Context, userID uint) error {
	if u.db == nil {
		return xerror.New("rbac dao.userDepartment: database connection " + DBName() + " unavailable")
	}
	if err := u.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Delete(&model.UserDepartment{}).Error; err != nil {
		return wrapDBErr(err)
	}
	return nil
}

// DepartmentsOfUser 绑定部门实体（启用部门）。
func (u *userDepartment) DepartmentsOfUser(ctx context.Context, userID uint) ([]model.Department, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.userDepartment: database connection " + DBName() + " unavailable")
	}
	var depts []model.Department
	err := u.db.WithContext(ctx).
		Model(&model.Department{}).
		Joins("JOIN user_departments ud ON ud.department_id = departments.id AND ud.deleted_at IS NULL").
		Where("ud.user_id = ? AND departments.state = 1", userID).
		Find(&depts).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return depts, nil
}

// RowsOfUser 绑定行列表。
func (u *userDepartment) RowsOfUser(ctx context.Context, userID uint) ([]model.UserDepartment, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.userDepartment: database connection " + DBName() + " unavailable")
	}
	var rows []model.UserDepartment
	err := u.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Find(&rows).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return rows, nil
}

// PrimaryDepartmentOfUser 主部门（is_primary=true 的第一条；无则 nil）。
func (u *userDepartment) PrimaryDepartmentOfUser(ctx context.Context, userID uint) (*model.Department, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.userDepartment: database connection " + DBName() + " unavailable")
	}
	var dept model.Department
	err := u.db.WithContext(ctx).
		Model(&model.Department{}).
		Joins("JOIN user_departments ud ON ud.department_id = departments.id AND ud.deleted_at IS NULL AND ud.is_primary = TRUE").
		Where("ud.user_id = ? AND departments.state = 1", userID).
		First(&dept).Error
	if err != nil {
		if isRecordNotFound(err) {
			return nil, nil
		}
		return nil, wrapDBErr(err)
	}
	return &dept, nil
}

// ReplaceUserDepartments 用户-部门全量替换（事务原子；主部门标记随行更新）。
func (u *userDepartment) ReplaceUserDepartments(ctx context.Context, userID uint, rows []*model.UserDepartment) error {
	if u.db == nil {
		return xerror.New("rbac dao.userDepartment: database connection " + DBName() + " unavailable")
	}
	ids := make([]uint, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.DepartmentID)
	}

	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if dedup := uniqueIDs(ids); len(dedup) > 0 {
			var cnt int64
			if err := tx.Model(&model.Department{}).Where("id IN ?", dedup).Count(&cnt).Error; err != nil {
				return wrapDBErr(err)
			}
			if cnt != int64(len(dedup)) {
				return xerror.NewXCode(ecode.DeptNotFound)
			}
		}

		current := make(map[uint]bool)
		var curIDs []uint
		if err := tx.Model(&model.UserDepartment{}).Where("user_id = ?", userID).
			Pluck("department_id", &curIDs).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}
		for _, id := range curIDs {
			current[id] = true
		}
		target := make(map[uint]bool)
		for _, r := range rows {
			target[r.DepartmentID] = true
		}

		var toDel []uint
		for id := range current {
			if !target[id] {
				toDel = append(toDel, id)
			}
		}
		if len(toDel) > 0 {
			if err := tx.Where("user_id = ? AND department_id IN ?", userID, toDel).
				Delete(&model.UserDepartment{}).Error; err != nil {
				return xerror.WrapWithXCode(err, xcode.DBFailed)
			}
		}

		for _, r := range rows {
			if current[r.DepartmentID] {
				if err := tx.Model(&model.UserDepartment{}).
					Where("user_id = ? AND department_id = ?", userID, r.DepartmentID).
					Update("is_primary", r.IsPrimary).Error; err != nil {
					return xerror.WrapWithXCode(err, xcode.DBFailed)
				}
				continue
			}
			var revived int64
			if err := tx.Unscoped().Model(&model.UserDepartment{}).
				Where("user_id = ? AND department_id = ?", userID, r.DepartmentID).
				Count(&revived).Error; err != nil {
				return xerror.WrapWithXCode(err, xcode.DBFailed)
			}
			if revived > 0 {
				if err := tx.Unscoped().Model(&model.UserDepartment{}).
					Where("user_id = ? AND department_id = ?", userID, r.DepartmentID).
					Updates(map[string]any{"deleted_at": nil, "is_primary": r.IsPrimary}).Error; err != nil {
					return xerror.WrapWithXCode(err, xcode.DBFailed)
				}
				continue
			}
			row := &model.UserDepartment{UserID: userID, DepartmentID: r.DepartmentID, IsPrimary: r.IsPrimary}
			if err := tx.Create(row).Error; err != nil {
				return xerror.WrapWithXCode(err, xcode.DBFailed)
			}
		}
		return nil
	})
}
