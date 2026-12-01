package dao

import (
	"context"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/framework/dbrepo"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/filter"
	"server-api/modules/rbac/internal/model"
)

// IPermission 权限点数据访问（标准 dbrepo 组合+用户权限集 join+sync 定位）。
type IPermission interface {
	First(ctx context.Context, id uint) (*model.Permission, error)
	FirstByAPIPoint(ctx context.Context, method, path string) (*model.Permission, error)
	Create(ctx context.Context, p *model.Permission) error
	Update(ctx context.Context, id uint, p *model.Permission, fields ...string) error
	Delete(ctx context.Context, id uint) (int64, error)
	Paginate(ctx context.Context, option dbquery.IQuery[filter.Permission]) ([]*model.Permission, uint, error)
	PermissionsOfUser(ctx context.Context, userID uint) ([]model.Permission, error)
	// ListByIDs 按 id 集批量查询。
	ListByIDs(ctx context.Context, ids []uint) ([]model.Permission, error)
}

type permission struct {
	db       *gorm.DB
	dao      dbrepo.IDAO[model.Permission]
	searcher dbrepo.ISearcher[model.Permission, filter.Permission]
}

// NewPermission 权限点访问工厂。
func NewPermission() IPermission {
	result := &permission{}
	db, _ := global.Database().Get(DBName())
	d, _ := dbrepo.NewDAO[model.Permission](db)
	s, _ := dbrepo.NewSearcher[model.Permission, filter.Permission](db,
		dbrepo.WithFilterTransfer[model.Permission, filter.Permission](result.buildFilter),
		dbrepo.WithSortMapping[model.Permission, filter.Permission](result.getSortMapping()),
	)
	result.db, result.dao, result.searcher = db, d, s
	return result
}

func (u *permission) First(ctx context.Context, id uint) (*model.Permission, error) {
	p, err := u.dao.First(ctx, id)
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return p, nil
}

// FirstByAPIPoint 按 method+path 定位 API 权限点（sync 命令 upsert 依据）。
func (u *permission) FirstByAPIPoint(ctx context.Context, method, path string) (*model.Permission, error) {
	var p model.Permission
	err := u.db.WithContext(ctx).
		Where("method = ? AND path = ? AND type = ?", method, path, attr.PermissionTypeAPI).
		First(&p).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return &p, nil
}

func (u *permission) Create(ctx context.Context, p *model.Permission) error {
	if err := u.dao.Create(ctx, p); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *permission) Update(ctx context.Context, id uint, p *model.Permission, fields ...string) error {
	if err := u.dao.Update(ctx, id, p, fields...); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *permission) Delete(ctx context.Context, id uint) (int64, error) {
	rows, err := u.dao.Delete(ctx, id)
	if err != nil {
		return 0, wrapDBErr(err)
	}
	return rows, nil
}

func (u *permission) Paginate(ctx context.Context, option dbquery.IQuery[filter.Permission]) ([]*model.Permission, uint, error) {
	list, total, err := u.searcher.Paginate(ctx, option)
	if err != nil {
		return nil, 0, wrapDBErr(err)
	}
	return list, total, nil
}

// PermissionsOfUser 用户的启用权限点集（经角色 join；停用角色/权限点不参与授权；
// perm2 多角色共享经 DISTINCT 去重）。
func (u *permission) PermissionsOfUser(ctx context.Context, userID uint) ([]model.Permission, error) {
	var perms []model.Permission
	err := u.db.WithContext(ctx).
		Model(&model.Permission{}).
		Distinct().
		Joins("JOIN role_permissions rp ON rp.permission_id = permissions.id AND rp.deleted_at IS NULL").
		Joins("JOIN rbac_user_roles rur ON rur.role_id = rp.role_id AND rur.deleted_at IS NULL").
		Joins("JOIN roles r ON r.id = rur.role_id AND r.state = 1 AND r.deleted_at IS NULL").
		Where("rur.user_id = ? AND permissions.state = 1", userID).
		Find(&perms).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return perms, nil
}

func (u *permission) buildFilter(f *filter.Permission, db *gorm.DB) *gorm.DB {
	if db == nil {
		db = u.db.Model(&model.Permission{})
	}
	if v := f.Type; v != nil {
		db = db.Where("type = ?", *v)
	}
	if v := f.Method; len(v) > 0 {
		db = db.Where("method = ?", v)
	}
	if v := f.PathLike; len(v) > 0 {
		db = db.Where("path like ?", "%"+v+"%")
	}
	if v := f.State; v != nil {
		db = db.Where("state = ?", *v)
	}
	return db
}

func (u *permission) getSortMapping() *dbquery.SortMapping {
	return dbquery.NewSortMapping(
		dbquery.WithSortKeyMap(map[string]string{
			"created_at": "created_at",
			"path":       "path",
		}),
		dbquery.WithDefaultSort("created_at"),
	)
}

// ListByIDs 按 id 集批量查询（空集返回空）。
func (u *permission) ListByIDs(ctx context.Context, ids []uint) ([]model.Permission, error) {
	if len(ids) == 0 {
		return []model.Permission{}, nil
	}
	var perms []model.Permission
	if err := u.db.WithContext(ctx).Where("id IN ?", ids).Find(&perms).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	return perms, nil
}
