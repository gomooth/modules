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
	// AllIncludeDisabled 全量菜单（含停用；归属解析 path 索引底表）。
	AllIncludeDisabled(ctx context.Context) ([]model.Menu, error)
	// CountByPermissionID 以其为页面入口权限点的未删菜单数（入口锁定判定）。
	CountByPermissionID(ctx context.Context, permissionID uint) (int64, error)
	// CountChildren 未删子节点数（删除守卫——有子菜单禁止直删父节点）。
	CountChildren(ctx context.Context, id uint) (int64, error)
	// ListByIDs 按 id 集批量查询（空集返回空）。
	ListByIDs(ctx context.Context, ids []uint) ([]model.Menu, error)
	// CreateBaseline 菜单树基线一次性建线（含软删全表计数 >0 即返 false 不写；
	// 否则单事务递归建行，页面入口权限点经回调解析为 permission_id）。
	CreateBaseline(ctx context.Context, seeds []model.MenuSeed, resolvePermission func(method, path string) (uint, bool)) (bool, error)
	// BackfillMissing 增量菜单补种（只加不删）：种子树按 path 含软删逐节点
	// 幂等补建缺失行——已存在（含软删）跳过，绝不复活被删菜单、绝不覆盖
	// 管理员修改；软删父下的缺行子不补（不挂到已删父下）；空 path 节点无法
	// 按 path 幂等匹配，不补。逐节点独立写入、无事务（与基线建线的整树同生
	// 同滚不同）：中途失败已建行保留，重跑续补。页面入口权限点经回调解析为
	// permission_id（解析不到落 0 不阻断）。返回补建的菜单 path（建线序——
	// 父先于子）。
	BackfillMissing(ctx context.Context, seeds []model.MenuSeed, resolvePermission func(method, path string) (uint, bool)) ([]string, error)
}

type menu struct {
	db       *gorm.DB
	dao      dbrepo.IDAO[model.Menu]
	searcher dbrepo.ISearcher[model.Menu, filter.Menu]
}

// NewMenu 菜单访问工厂（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewMenu() IMenu {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &menu{}
	}
	result := &menu{db: db}
	d, err := dbrepo.NewDAO[model.Menu](db)
	if err != nil {
		return &menu{}
	}
	s, err := dbrepo.NewSearcher[model.Menu, filter.Menu](db,
		dbrepo.WithFilterTransfer[model.Menu, filter.Menu](result.buildFilter),
		dbrepo.WithSortMapping[model.Menu, filter.Menu](result.getSortMapping()),
	)
	if err != nil {
		return &menu{}
	}
	result.dao, result.searcher = d, s
	return result
}

func (u *menu) First(ctx context.Context, id uint) (*model.Menu, error) {
	if u.dao == nil {
		return nil, xerror.New("rbac dao.menu: database connection " + DBName() + " unavailable")
	}
	m, err := u.dao.First(ctx, id)
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return m, nil
}

func (u *menu) Create(ctx context.Context, m *model.Menu) error {
	if u.dao == nil {
		return xerror.New("rbac dao.menu: database connection " + DBName() + " unavailable")
	}
	if err := u.dao.Create(ctx, m); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *menu) Save(ctx context.Context, m *model.Menu) error {
	if u.dao == nil {
		return xerror.New("rbac dao.menu: database connection " + DBName() + " unavailable")
	}
	if err := u.dao.Save(ctx, m); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *menu) Delete(ctx context.Context, id uint) (int64, error) {
	if u.dao == nil {
		return 0, xerror.New("rbac dao.menu: database connection " + DBName() + " unavailable")
	}
	rows, err := u.dao.Delete(ctx, id)
	if err != nil {
		return 0, wrapDBErr(err)
	}
	return rows, nil
}

func (u *menu) Paginate(ctx context.Context, option dbquery.IQuery[filter.Menu]) ([]*model.Menu, uint, error) {
	if u.searcher == nil {
		return nil, 0, xerror.New("rbac dao.menu: database connection " + DBName() + " unavailable")
	}
	list, total, err := u.searcher.Paginate(ctx, option)
	if err != nil {
		return nil, 0, wrapDBErr(err)
	}
	return list, total, nil
}

// MenusOfUser 用户授权的启用菜单。同一菜单经多个角色到达时在查询源头去重
// （DISTINCT 作用于菜单全列——join 只取 menus.* 列，去重即按整行；方言无关）。
func (u *menu) MenusOfUser(ctx context.Context, userID uint) ([]model.Menu, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.menu: database connection " + DBName() + " unavailable")
	}
	var menus []model.Menu
	err := u.db.WithContext(ctx).
		Model(&model.Menu{}).
		Distinct().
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
	if u.db == nil {
		return nil, xerror.New("rbac dao.menu: database connection " + DBName() + " unavailable")
	}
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

// AllIncludeDisabled 全量菜单（含停用）：归属解析以 path 建索引用——解析只管
// id 指向，停用与否归展示层判定「未归属」。按 sort asc, id asc 稳定序。
func (u *menu) AllIncludeDisabled(ctx context.Context) ([]model.Menu, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.menu: database connection " + DBName() + " unavailable")
	}
	var menus []model.Menu
	err := u.db.WithContext(ctx).
		Order("sort asc, id asc").
		Find(&menus).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return menus, nil
}

// CountByPermissionID 以其为页面入口权限点的未删菜单数（软删行不计——软删
// 视同不存在；停用菜单仍是入口，计入）。
func (u *menu) CountByPermissionID(ctx context.Context, permissionID uint) (int64, error) {
	if u.db == nil {
		return 0, xerror.New("rbac dao.menu: database connection " + DBName() + " unavailable")
	}
	var cnt int64
	err := u.db.WithContext(ctx).
		Model(&model.Menu{}).
		Where("permission_id = ?", permissionID).
		Count(&cnt).Error
	if err != nil {
		return 0, wrapDBErr(err)
	}
	return cnt, nil
}

// CountChildren 未删子节点数（软删行不计——软删视同不存在）。
func (u *menu) CountChildren(ctx context.Context, id uint) (int64, error) {
	if u.db == nil {
		return 0, xerror.New("rbac dao.menu: database connection " + DBName() + " unavailable")
	}
	var cnt int64
	err := u.db.WithContext(ctx).
		Model(&model.Menu{}).
		Where("parent_id = ?", id).
		Count(&cnt).Error
	if err != nil {
		return 0, wrapDBErr(err)
	}
	return cnt, nil
}

// ListByIDs 按 id 集批量查询（空集返回空）。
func (u *menu) ListByIDs(ctx context.Context, ids []uint) ([]model.Menu, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.menu: database connection " + DBName() + " unavailable")
	}
	if len(ids) == 0 {
		return []model.Menu{}, nil
	}
	var menus []model.Menu
	if err := u.db.WithContext(ctx).Where("id IN ?", ids).Find(&menus).Error; err != nil {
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
