package dao

import (
	"context"
	"errors"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/filter"
	"server-api/modules/rbac/internal/model"
)

// IRole 角色数据访问（标准 dbrepo 组合+用户归属 join）。
type IRole interface {
	First(ctx context.Context, id uint) (*model.Role, error)
	FirstByTitle(ctx context.Context, title string) (*model.Role, error)
	// FirstByTitleUnscoped 按角色名定位（含软删行——种子纠正需区分
	// 「行不存在」与「行被软删」两态）；不存在返回 gorm.ErrRecordNotFound。
	FirstByTitleUnscoped(ctx context.Context, title string) (*model.Role, error)
	// Restore 复活软删角色并回启用态（软删行占用标题唯一索引，恢复只能
	// 走复活而非新建——新建必撞唯一索引）。
	Restore(ctx context.Context, id uint) error
	Create(ctx context.Context, r *model.Role) error
	Save(ctx context.Context, r *model.Role) error
	Delete(ctx context.Context, id uint) (int64, error)
	Update(ctx context.Context, id uint, r *model.Role, fields ...string) error
	Paginate(ctx context.Context, option dbquery.IQuery[filter.Role]) ([]*model.Role, uint, error)
	RolesOfUser(ctx context.Context, userID uint) ([]model.Role, error)
	// SetScope 角色数据权限设置（data_scope+自定义部门集替换——跨 role 与
	// role_departments 事务原子）。
	SetScope(ctx context.Context, roleID uint, scope attr.DataScope, departmentIDs []uint) error
}

type role struct {
	db       *gorm.DB
	dao      dbrepo.IDAO[model.Role]
	searcher dbrepo.ISearcher[model.Role, filter.Role]
}

// NewRole 角色访问工厂。
func NewRole() IRole {
	result := &role{}
	db, _ := global.Database().Get(DBName())
	d, _ := dbrepo.NewDAO[model.Role](db)
	s, _ := dbrepo.NewSearcher[model.Role, filter.Role](db,
		dbrepo.WithFilterTransfer[model.Role, filter.Role](result.buildFilter),
		dbrepo.WithSortMapping[model.Role, filter.Role](result.getSortMapping()),
	)
	result.db, result.dao, result.searcher = db, d, s
	return result
}

func (u *role) First(ctx context.Context, id uint) (*model.Role, error) {
	r, err := u.dao.First(ctx, id)
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return r, nil
}

// FirstByTitle 按角色名定位（种子按保留名幂等定位依据）。
func (u *role) FirstByTitle(ctx context.Context, title string) (*model.Role, error) {
	var r model.Role
	err := u.db.WithContext(ctx).Where("title = ?", title).First(&r).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return &r, nil
}

// FirstByTitleUnscoped 含软删行定位（不存在返回 gorm.ErrRecordNotFound 原始值，
// 便于调用方区分「行不存在」与「行被软删」两态——种子纠正的分支依据）。
func (u *role) FirstByTitleUnscoped(ctx context.Context, title string) (*model.Role, error) {
	var r model.Role
	err := u.db.WithContext(ctx).Unscoped().Where("title = ?", title).First(&r).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		return nil, wrapDBErr(err)
	}
	return &r, nil
}

// Restore 复活软删角色（清软删标记并回启用态）。
func (u *role) Restore(ctx context.Context, id uint) error {
	err := u.db.WithContext(ctx).Unscoped().Model(&model.Role{}).
		Where("id = ?", id).
		Updates(map[string]any{"deleted_at": nil, "state": 1}).Error
	if err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *role) Create(ctx context.Context, r *model.Role) error {
	if err := u.dao.Create(ctx, r); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *role) Save(ctx context.Context, r *model.Role) error {
	if err := u.dao.Save(ctx, r); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *role) Delete(ctx context.Context, id uint) (int64, error) {
	rows, err := u.dao.Delete(ctx, id)
	if err != nil {
		return 0, wrapDBErr(err)
	}
	return rows, nil
}

func (u *role) Update(ctx context.Context, id uint, r *model.Role, fields ...string) error {
	if err := u.dao.Update(ctx, id, r, fields...); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *role) Paginate(ctx context.Context, option dbquery.IQuery[filter.Role]) ([]*model.Role, uint, error) {
	list, total, err := u.searcher.Paginate(ctx, option)
	if err != nil {
		return nil, 0, wrapDBErr(err)
	}
	return list, total, nil
}

// RolesOfUser 用户持有的启用角色（软删除与停用角色均不参与授权）。
func (u *role) RolesOfUser(ctx context.Context, userID uint) ([]model.Role, error) {
	var roles []model.Role
	err := u.db.WithContext(ctx).
		Model(&model.Role{}).
		Joins("JOIN rbac_user_roles rur ON rur.role_id = roles.id AND rur.deleted_at IS NULL").
		Where("rur.user_id = ? AND roles.state = 1", userID).
		Find(&roles).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return roles, nil
}

func (u *role) buildFilter(f *filter.Role, db *gorm.DB) *gorm.DB {
	if db == nil {
		db = u.db.Model(&model.Role{})
	}
	if v := f.TitleLike; len(v) > 0 {
		db = db.Where("title like ?", "%"+v+"%")
	}
	if v := f.State; v != nil {
		db = db.Where("state = ?", *v)
	}
	return db
}

func (u *role) getSortMapping() *dbquery.SortMapping {
	return dbquery.NewSortMapping(
		dbquery.WithSortKeyMap(map[string]string{
			"created_at": "created_at",
			"title":      "title",
		}),
		dbquery.WithDefaultSort("created_at"),
	)
}

// isRecordNotFound 原始 gorm NotFound 判定（PrimaryDepartment 的「无主部门=
// 非错误」语义需要区分原始错误）。
func isRecordNotFound(err error) bool {
	return err != nil && errors.Is(err, gorm.ErrRecordNotFound)
}

// wrapDBErr DAO 错误统一包装：记录不存在 → DBRecordNotFound，其余 → DBFailed。
func wrapDBErr(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return xerror.NewXCode(xcode.DBRecordNotFound)
	}
	return xerror.WrapWithXCode(err, xcode.DBFailed)
}

// SetScope 角色数据权限设置（事务原子）。
func (u *role) SetScope(ctx context.Context, roleID uint, scope attr.DataScope, departmentIDs []uint) error {
	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.Role{}).Where("id = ?", roleID).
			Update("data_scope", scope).Error; err != nil {
			return wrapDBErr(err)
		}

		if scope != attr.DataScopeCustom {
			// 非自定义策略：清空自定义集（悬挂集不参与解析但保持整洁）
			if err := tx.Where("role_id = ?", roleID).
				Delete(&model.RoleDepartment{}).Error; err != nil {
				return xerror.WrapWithXCode(err, xcode.DBFailed)
			}
			return nil
		}

		if dedup := uniqueIDs(departmentIDs); len(dedup) > 0 {
			var cnt int64
			if err := tx.Model(&model.Department{}).Where("id IN ?", dedup).Count(&cnt).Error; err != nil {
				return wrapDBErr(err)
			}
			if cnt != int64(len(dedup)) {
				return xerror.NewXCode(ecode.DeptNotFound)
			}
		}
		return replaceJoinRows(tx, roleID, "role_id", departmentIDs,
			&model.RoleDepartment{}, "department_id",
			func(did uint) any { return &model.RoleDepartment{RoleID: roleID, DepartmentID: did} })
	})
}
