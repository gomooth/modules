package dao

import (
	"context"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/filter"
	"server-api/modules/rbac/internal/model"
)

// IDepartment 部门数据访问（全表启用拉取——树构建数据源）。
type IDepartment interface {
	First(ctx context.Context, id uint) (*model.Department, error)
	Create(ctx context.Context, d *model.Department) error
	Save(ctx context.Context, d *model.Department) error
	Delete(ctx context.Context, id uint) (int64, error)
	Paginate(ctx context.Context, option dbquery.IQuery[filter.Department]) ([]*model.Department, uint, error)
	// All 启用部门全集（邻接表→内存建树的数据源；量级小）。
	All(ctx context.Context) ([]model.Department, error)
	// HasChildren 是否存在子部门（不论启用状态——删除防御口径）。
	HasChildren(ctx context.Context, id uint) (bool, error)
}

type department struct {
	db       *gorm.DB
	dao      dbrepo.IDAO[model.Department]
	searcher dbrepo.ISearcher[model.Department, filter.Department]
}

// NewDepartment 部门访问工厂（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewDepartment() IDepartment {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &department{}
	}
	result := &department{db: db}
	d, err := dbrepo.NewDAO[model.Department](db)
	if err != nil {
		return &department{}
	}
	s, err := dbrepo.NewSearcher[model.Department, filter.Department](db,
		dbrepo.WithFilterTransfer[model.Department, filter.Department](result.buildFilter),
		dbrepo.WithSortMapping[model.Department, filter.Department](result.getSortMapping()),
	)
	if err != nil {
		return &department{}
	}
	result.dao, result.searcher = d, s
	return result
}

func (u *department) First(ctx context.Context, id uint) (*model.Department, error) {
	if u.dao == nil {
		return nil, xerror.New("rbac dao.department: database connection " + DBName() + " unavailable")
	}
	d, err := u.dao.First(ctx, id)
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return d, nil
}

func (u *department) Create(ctx context.Context, d *model.Department) error {
	if u.dao == nil {
		return xerror.New("rbac dao.department: database connection " + DBName() + " unavailable")
	}
	if err := u.dao.Create(ctx, d); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *department) Save(ctx context.Context, d *model.Department) error {
	if u.dao == nil {
		return xerror.New("rbac dao.department: database connection " + DBName() + " unavailable")
	}
	if err := u.dao.Save(ctx, d); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *department) Delete(ctx context.Context, id uint) (int64, error) {
	if u.dao == nil {
		return 0, xerror.New("rbac dao.department: database connection " + DBName() + " unavailable")
	}
	rows, err := u.dao.Delete(ctx, id)
	if err != nil {
		return 0, wrapDBErr(err)
	}
	return rows, nil
}

func (u *department) Paginate(ctx context.Context, option dbquery.IQuery[filter.Department]) ([]*model.Department, uint, error) {
	if u.searcher == nil {
		return nil, 0, xerror.New("rbac dao.department: database connection " + DBName() + " unavailable")
	}
	list, total, err := u.searcher.Paginate(ctx, option)
	if err != nil {
		return nil, 0, wrapDBErr(err)
	}
	return list, total, nil
}

// All 启用部门全集（sort 排序）。
func (u *department) All(ctx context.Context) ([]model.Department, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.department: database connection " + DBName() + " unavailable")
	}
	var depts []model.Department
	err := u.db.WithContext(ctx).
		Where("state = 1").
		Order("sort asc, id asc").
		Find(&depts).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return depts, nil
}

// HasChildren 子部门存在性（不设状态条件：停用子部门同样阻断父级删除）。
func (u *department) HasChildren(ctx context.Context, id uint) (bool, error) {
	if u.db == nil {
		return false, xerror.New("rbac dao.department: database connection " + DBName() + " unavailable")
	}
	var count int64
	err := u.db.WithContext(ctx).Model(&model.Department{}).
		Where("parent_id = ?", id).
		Count(&count).Error
	if err != nil {
		return false, wrapDBErr(err)
	}
	return count > 0, nil
}

func (u *department) buildFilter(f *filter.Department, db *gorm.DB) *gorm.DB {
	if db == nil {
		db = u.db.Model(&model.Department{})
	}
	if v := f.TitleLike; len(v) > 0 {
		db = db.Where("title like ?", "%"+v+"%")
	}
	if v := f.State; v != nil {
		db = db.Where("state = ?", *v)
	}
	return db
}

func (u *department) getSortMapping() *dbquery.SortMapping {
	return dbquery.NewSortMapping(
		dbquery.WithSortKeyMap(map[string]string{
			"created_at": "created_at",
			"sort":       "sort",
		}),
		dbquery.WithDefaultSort("sort"),
	)
}
