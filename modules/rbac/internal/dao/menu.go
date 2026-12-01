package dao

import (
	"context"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/framework/dbrepo"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/filter"
	"server-api/modules/rbac/internal/model"
)

// IMenu 菜单数据访问（标准组合+用户菜单 join）。
type IMenu interface {
	First(ctx context.Context, id uint) (*model.Menu, error)
	Create(ctx context.Context, m *model.Menu) error
	Save(ctx context.Context, m *model.Menu) error
	Delete(ctx context.Context, id uint) (int64, error)
	Paginate(ctx context.Context, option dbquery.IQuery[filter.Menu]) ([]*model.Menu, uint, error)
	// MenusOfUser 用户授权的启用菜单（经 role_menus join；停用菜单不参与）。
	MenusOfUser(ctx context.Context, userID uint) ([]model.Menu, error)
	// All 启用菜单全集（树形响应数据源）。
	All(ctx context.Context) ([]model.Menu, error)
}

type menu struct {
	db       *gorm.DB
	dao      dbrepo.IDAO[model.Menu]
	searcher dbrepo.ISearcher[model.Menu, filter.Menu]
}

// NewMenu 菜单访问工厂。
func NewMenu() IMenu {
	result := &menu{}
	db, _ := global.Database().Get(DBName())
	d, _ := dbrepo.NewDAO[model.Menu](db)
	s, _ := dbrepo.NewSearcher[model.Menu, filter.Menu](db,
		dbrepo.WithFilterTransfer[model.Menu, filter.Menu](result.buildFilter),
		dbrepo.WithSortMapping[model.Menu, filter.Menu](result.getSortMapping()),
	)
	result.db, result.dao, result.searcher = db, d, s
	return result
}

func (u *menu) First(ctx context.Context, id uint) (*model.Menu, error) {
	m, err := u.dao.First(ctx, id)
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return m, nil
}

func (u *menu) Create(ctx context.Context, m *model.Menu) error {
	if err := u.dao.Create(ctx, m); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *menu) Save(ctx context.Context, m *model.Menu) error {
	if err := u.dao.Save(ctx, m); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *menu) Delete(ctx context.Context, id uint) (int64, error) {
	rows, err := u.dao.Delete(ctx, id)
	if err != nil {
		return 0, wrapDBErr(err)
	}
	return rows, nil
}

func (u *menu) Paginate(ctx context.Context, option dbquery.IQuery[filter.Menu]) ([]*model.Menu, uint, error) {
	list, total, err := u.searcher.Paginate(ctx, option)
	if err != nil {
		return nil, 0, wrapDBErr(err)
	}
	return list, total, nil
}

// MenusOfUser 用户授权的启用菜单。
func (u *menu) MenusOfUser(ctx context.Context, userID uint) ([]model.Menu, error) {
	var menus []model.Menu
	err := u.db.WithContext(ctx).
		Model(&model.Menu{}).
		Joins("JOIN role_menus rm ON rm.menu_id = menus.id AND rm.deleted_at IS NULL").
		Joins("JOIN rbac_user_roles rur ON rur.role_id = rm.role_id AND rur.deleted_at IS NULL").
		Joins("JOIN roles r ON r.id = rur.role_id AND r.state = 1 AND r.deleted_at IS NULL").
		Where("rur.user_id = ? AND menus.state = 1", userID).
		Find(&menus).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return menus, nil
}

// All 启用菜单全集。
func (u *menu) All(ctx context.Context) ([]model.Menu, error) {
	var menus []model.Menu
	err := u.db.WithContext(ctx).
		Where("state = 1").
		Order("sort asc, id asc").
		Find(&menus).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return menus, nil
}

func (u *menu) buildFilter(f *filter.Menu, db *gorm.DB) *gorm.DB {
	if db == nil {
		db = u.db.Model(&model.Menu{})
	}
	if v := f.TitleLike; len(v) > 0 {
		db = db.Where("title like ?", "%"+v+"%")
	}
	if v := f.State; v != nil {
		db = db.Where("state = ?", *v)
	}
	return db
}

func (u *menu) getSortMapping() *dbquery.SortMapping {
	return dbquery.NewSortMapping(
		dbquery.WithSortKeyMap(map[string]string{
			"created_at": "created_at",
			"sort":       "sort",
		}),
		dbquery.WithDefaultSort("sort"),
	)
}
