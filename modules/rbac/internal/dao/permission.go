package dao

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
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
	// UserIDsOfPermission 按权限点反查持有用户 id（精确 method+path 定位启用 API
	// 点，双形态同义；「启用角色路径 ∪ 账号直授」持有者并集，去重升序）。
	UserIDsOfPermission(ctx context.Context, method, path string) ([]uint, error)
	// ListByIDs 按 id 集批量查询。
	ListByIDs(ctx context.Context, ids []uint) ([]model.Permission, error)
	// ListUnresolvedAPIPoints 取「归属未解析」的全部 API 权限点行（启动补解析
	// 数据源——不再路由驱动，路由已下线的存量行同样参与）：menu_id IS NULL，
	// 或悬空——指向已软删/不存在的菜单（改造删旧页建新页后旧归属失效，须
	// 重解析）。已钉未归属（0）与指向活菜单的行不取（前者是编辑面钉值，
	// 后者归属有效）。
	ListUnresolvedAPIPoints(ctx context.Context) ([]model.Permission, error)
	// ListAPIPoints 全量 API 权限点行（存量路由过滤退役的匹配数据源：宿主
	// 按行 (method, path) 判定——含路由已消失的遗留行；仅取判定的最小列）。
	ListAPIPoints(ctx context.Context) ([]model.Permission, error)
	// RetireAPIPoints 退役指定 API 权限点行（宿主路由过滤的存量处置）：单事务
	// 先清角色绑定与用户直授（软删）、解引用页面入口（menus.permission_id 置 0
	// ——入口点随页面，指到被退役行即失去入口语义），再软删行。返回（软删行数,
	// 清掉的绑定数）。不存在的 id 跳过（幂等）。
	RetireAPIPoints(ctx context.Context, ids []uint) (int64, int64, error)
	// Modify 名称/启停与归属菜单单事务写入（menuID 为 nil 不动归属；0=钉为
	// 未归属；>0 归属——入口锁与菜单存在性由调用方判定）。
	Modify(ctx context.Context, id uint, title string, state int8, menuID *uint) error
	// UpdateMenuIDIfUnresolved 仅当归属仍未解析（NULL）或悬空（指向已软删/
	// 不存在的菜单）时改写（启动补解析——已钉未归属的 0 与指向活菜单的值绝不
	// 动，并发补解析/编辑互不覆盖）。返回是否有行被更新。
	UpdateMenuIDIfUnresolved(ctx context.Context, id, menuID uint) (bool, error)
	// UpdateMenuIDIfDangling 仅当归属悬空（menu_id 非 0 且指向已软删/不存在的
	// 菜单）时改写（页面入口点的悬空修正专用——入口归属随页面，指向它的活菜单
	// 即正确归属；NULL 是入口点的设计态不回填，指向活菜单绝不覆盖）。
	UpdateMenuIDIfDangling(ctx context.Context, id, menuID uint) (bool, error)
	// ConvergeDuplicateAPIPoints 存量重复权限点收敛（同 (method, path, type)
	// 组内保留最小 id）：迁移角色绑定、用户直授与页面入口引用后软删多余行，
	// 返回（收敛行数, 迁移绑定数——页面入口改指不计入）。
	ConvergeDuplicateAPIPoints(ctx context.Context) (int64, int64, error)
}

type permission struct {
	db       *gorm.DB
	dao      dbrepo.IDAO[model.Permission]
	searcher dbrepo.ISearcher[model.Permission, filter.Permission]
}

// NewPermission 权限点访问工厂（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewPermission() IPermission {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &permission{}
	}
	result := &permission{db: db}
	d, err := dbrepo.NewDAO[model.Permission](db)
	if err != nil {
		return &permission{}
	}
	s, err := dbrepo.NewSearcher[model.Permission, filter.Permission](db,
		dbrepo.WithFilterTransfer[model.Permission, filter.Permission](result.buildFilter),
		dbrepo.WithSortMapping[model.Permission, filter.Permission](result.getSortMapping()),
	)
	if err != nil {
		return &permission{}
	}
	result.dao, result.searcher = d, s
	return result
}

func (u *permission) First(ctx context.Context, id uint) (*model.Permission, error) {
	if u.dao == nil {
		return nil, xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	p, err := u.dao.First(ctx, id)
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return p, nil
}

// FirstByAPIPoint 按 method+path 定位 API 权限点（sync 命令 upsert 依据）：
// 不存在返回 (nil, nil)（正常新建分支），真实读错误（连接失败等）原样上抛
// ——调用方据此中止而非吞错新建。
func (u *permission) FirstByAPIPoint(ctx context.Context, method, path string) (*model.Permission, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	var p model.Permission
	err := u.db.WithContext(ctx).
		Where("method = ? AND path = ? AND type = ?", method, path, attr.PermissionTypeAPI).
		First(&p).Error
	if isRecordNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return &p, nil
}

func (u *permission) Create(ctx context.Context, p *model.Permission) error {
	if u.dao == nil {
		return xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	if err := u.dao.Create(ctx, p); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *permission) Update(ctx context.Context, id uint, p *model.Permission, fields ...string) error {
	if u.dao == nil {
		return xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	if err := u.dao.Update(ctx, id, p, fields...); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *permission) Delete(ctx context.Context, id uint) (int64, error) {
	if u.dao == nil {
		return 0, xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	rows, err := u.dao.Delete(ctx, id)
	if err != nil {
		return 0, wrapDBErr(err)
	}
	return rows, nil
}

func (u *permission) Paginate(ctx context.Context, option dbquery.IQuery[filter.Permission]) ([]*model.Permission, uint, error) {
	if u.searcher == nil {
		return nil, 0, xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	list, total, err := u.searcher.Paginate(ctx, option)
	if err != nil {
		return nil, 0, wrapDBErr(err)
	}
	return list, total, nil
}

// PermissionsOfUser 用户的启用权限点集：角色路径 ∪ 直授（DISTINCT 去重——多角色
// 共享与直授重叠的同一点只计一次；停用角色/权限点不参与授权）；按 id 升序
// ——缓存载荷稳定。
func (u *permission) PermissionsOfUser(ctx context.Context, userID uint) ([]model.Permission, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	var perms []model.Permission
	if err := whereUserHoldsPermission(
		u.db.WithContext(ctx).Model(&model.Permission{}).Distinct(),
		userID,
	).Where("permissions.state = 1").
		Order("permissions.id ASC").
		Find(&perms).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	return perms, nil
}

// UserIDsOfPermission 按权限点反查持有用户 id：先按双形态 (method, path) 精确
// 定位启用的 API 权限点（目录/域名隔离两形态互为同义；软删行经 gorm 作用域
// 排除、停用点与非 API 类型行不含——授权判定同样只认启用 API 点），再取
// 「启用角色路径 ∪ 账号直授」两路持有者并集（持有定义与授权集查询
// PermissionsOfUser 同一份），合并去重升序。super 的全权是短路语义、不经权限
// 点绑定放权——仅持 super 的账号不在结果里。点定位为精确匹配，不做 ":x" 段与
// "/*" 尾缀的通配展开。无启用权限点命中返回空集（非 nil）。
func (u *permission) UserIDsOfPermission(ctx context.Context, method, path string) ([]uint, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	variants := model.APIPointPathVariants(path)
	conds := make([]string, 0, len(variants))
	args := make([]interface{}, 0, len(variants)*2)
	for _, p := range variants {
		conds = append(conds, "(method = ? AND path = ?)")
		args = append(args, method, p)
	}
	var perms []model.Permission
	if err := u.db.WithContext(ctx).
		Where("type = ?", attr.PermissionTypeAPI).
		Where("state = ?", 1).
		Where(strings.Join(conds, " OR "), args...).
		Find(&perms).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	if len(perms) == 0 {
		return []uint{}, nil
	}
	permIDs := make([]uint, 0, len(perms))
	for i := range perms {
		permIDs = append(permIDs, perms[i].ID)
	}

	// 角色路径：有效用户-角色绑定（软删经 gorm 作用域排除）+ 启用角色 + 有效角色-权限关联
	var roleIDs []uint
	if err := u.db.WithContext(ctx).
		Model(&model.RbacUserRole{}).
		Joins("JOIN role_permissions rp ON rp.role_id = rbac_user_roles.role_id AND rp.deleted_at IS NULL").
		Joins("JOIN roles r ON r.id = rbac_user_roles.role_id AND r.state = 1 AND r.deleted_at IS NULL").
		Where("rp.permission_id IN ?", permIDs).
		Pluck("rbac_user_roles.user_id", &roleIDs).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	// 直授路径：有效直授行（软删经 gorm 作用域排除）
	var directIDs []uint
	if err := u.db.WithContext(ctx).
		Model(&model.RbacUserPermission{}).
		Where("permission_id IN ?", permIDs).
		Pluck("user_id", &directIDs).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	ids := uniqueIDs(append(roleIDs, directIDs...))
	slices.Sort(ids)
	return ids, nil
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

// ConvergeDuplicateAPIPoints 存量重复权限点收敛：仅 API 类型权限点按
// (method, path) 分组，组内保留最小 id；指向多余行的角色绑定、用户直授与页面
// 入口引用先迁移改指保留行（绑定在保留行上同角色/同用户已有活绑定则去重软删；
// 保留行上仅有该角色/用户已软删绑定时先复活再迁（DB 唯一键不区分软删）），再
// 软删多余行。迁移先于软删：绑在较大 id 上的角色与用户不得因收敛静默失去权限
// 点；入口指向软删行的页面在合并授权时因入口不变量不可授权，须一并改指。迁移
// 数只计角色绑定与用户直授两类（页面入口改指不计入）。
func (u *permission) ConvergeDuplicateAPIPoints(ctx context.Context) (int64, int64, error) {
	if u.db == nil {
		return 0, 0, xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	var rows []model.Permission
	if err := u.db.WithContext(ctx).
		Select("id", "method", "path", "type").
		Where("type = ?", attr.PermissionTypeAPI).
		Order("id ASC").
		Find(&rows).Error; err != nil {
		return 0, 0, wrapDBErr(err)
	}

	type group struct {
		keep   uint
		extras []uint
	}
	groups := map[string]*group{}
	var order []string
	for _, r := range rows {
		key := fmt.Sprintf("%d|%s|%s", r.Type, r.Method, r.Path)
		g, ok := groups[key]
		if !ok {
			groups[key] = &group{keep: r.ID}
			order = append(order, key)
			continue
		}
		g.extras = append(g.extras, r.ID)
	}

	var merged, moved int64
	now := time.Now()
	err := u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		merged, moved = 0, 0
		for _, key := range order {
			g := groups[key]
			if len(g.extras) == 0 {
				continue
			}
			for _, extra := range g.extras {
				// 角色绑定与用户直授同一迁移规则
				n, err := migrateBindingsToKeeper(tx, "role_permissions", "role_id", g.keep, extra, now)
				if err != nil {
					return err
				}
				moved += n
				n, err = migrateBindingsToKeeper(tx, "rbac_user_permissions", "user_id", g.keep, extra, now)
				if err != nil {
					return err
				}
				moved += n
				// 页面入口引用改指保留行（先于多余行软删）：仅未删菜单——软删
				// 菜单视同不存在，不改写；updated_at 同绑定迁移口径随改指刷新
				if err := tx.Exec(
					"UPDATE menus SET permission_id = ?, updated_at = ? "+
						"WHERE permission_id = ? AND deleted_at IS NULL",
					g.keep, now, extra,
				).Error; err != nil {
					return err
				}
			}
			if err := tx.Delete(&model.Permission{}, g.extras).Error; err != nil {
				return err
			}
			merged += int64(len(g.extras))
		}
		return nil
	})
	if err != nil {
		return 0, 0, wrapDBErr(err)
	}
	return merged, moved, nil
}

// migrateBindingsToKeeper 把绑定表（role_permissions / rbac_user_permissions）中
// 指向被收敛权限点 extra 的活绑定迁到保留行 keep（调用方已在事务内）：
//  1. 复活迁移：保留行上同归属（角色/用户）的绑定已软删（DB 唯一键仍占用）
//     时先复活——直接改指会撞唯一键，归属两头落空；
//  2. 与保留行同归属的活绑定去重软删；
//  3. 其余活绑定改指保留行。
//
// table 与 ownerCol 为包内字面量常量（非外部输入）。子查询包一层派生表是
// MySQL 对「UPDATE 的 FROM 子句引用目标表」的限制。返回迁移（含复活）的绑定数。
func migrateBindingsToKeeper(tx *gorm.DB, table, ownerCol string, keep, extra uint, now time.Time) (int64, error) {
	// 某权限点上活绑定的归属集（占位符按各语句自己的权限点绑定）
	holders := "SELECT " + ownerCol + " FROM (SELECT " + ownerCol + " FROM " + table +
		" WHERE permission_id = ? AND deleted_at IS NULL) dup"
	var moved int64

	res := tx.Exec(
		"UPDATE "+table+" SET deleted_at = NULL, updated_at = ? "+
			"WHERE permission_id = ? AND deleted_at IS NOT NULL "+
			"AND "+ownerCol+" IN ("+holders+")",
		now, keep, extra,
	)
	if res.Error != nil {
		return 0, res.Error
	}
	moved += res.RowsAffected

	if err := tx.Exec(
		"UPDATE "+table+" SET deleted_at = ? "+
			"WHERE permission_id = ? AND deleted_at IS NULL "+
			"AND "+ownerCol+" IN ("+holders+")",
		now, extra, keep,
	).Error; err != nil {
		return moved, err
	}

	res = tx.Exec(
		"UPDATE "+table+" SET permission_id = ?, updated_at = ? "+
			"WHERE permission_id = ? AND deleted_at IS NULL",
		keep, now, extra,
	)
	if res.Error != nil {
		return moved, res.Error
	}
	return moved + res.RowsAffected, nil
}

// ListByIDs 按 id 集批量查询（空集返回空）。
func (u *permission) ListByIDs(ctx context.Context, ids []uint) ([]model.Permission, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	if len(ids) == 0 {
		return []model.Permission{}, nil
	}
	var perms []model.Permission
	if err := u.db.WithContext(ctx).Where("id IN ?", ids).Find(&perms).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	return perms, nil
}

// ListUnresolvedAPIPoints 取「归属未解析」的全部 API 权限点行：仅 API 类型，
// menu_id IS NULL 或悬空（指向已软删/不存在的菜单——NOT IN 活菜单 id 集；
// 0 是编辑面「未归属」钉值不算悬空）。不再路由驱动，路由已下线的存量行同样
// 参与补解析（下线端点的权限点仍留在授权树，按宿主归属表解析）。
func (u *permission) ListUnresolvedAPIPoints(ctx context.Context) ([]model.Permission, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	var perms []model.Permission
	err := u.db.WithContext(ctx).
		Where("type = ?", attr.PermissionTypeAPI).
		Where("(menu_id IS NULL OR (menu_id <> 0 AND menu_id NOT IN (?)))", u.liveMenuIDs()).
		Find(&perms).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return perms, nil
}

// liveMenuIDs 活菜单 id 子查询（悬空判定底表；软删菜单经 gorm 作用域排除，
// 空集时 NOT IN 空集恒真——悬空判定不因菜单全空而失明）。
func (u *permission) liveMenuIDs() *gorm.DB {
	return u.db.Model(&model.Menu{}).Select("id")
}

// ListAPIPoints 全量 API 权限点行（路由过滤退役的匹配数据源）：仅取匹配所需
// 的最小列（id/method/path），软删行经 gorm 作用域排除——已退役行不重复处置。
func (u *permission) ListAPIPoints(ctx context.Context) ([]model.Permission, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	var perms []model.Permission
	err := u.db.WithContext(ctx).
		Select("id", "method", "path").
		Where("type = ?", attr.PermissionTypeAPI).
		Find(&perms).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return perms, nil
}

// RetireAPIPoints 退役指定 API 权限点行（单事务）：角色绑定与用户直授清掉
// （软删——与管理员解绑同形态，审计可查）、页面入口引用解引用置 0（仅未删
// 菜单——软删菜单视同不存在，与存量收敛同口径），再软删行。迁移先于软删的
// 收敛口径在退役形态下无保留行可迁，直接清绑：被退役路由不再是权限点，绑定
// 它的角色与用户不得残留死绑定。
func (u *permission) RetireAPIPoints(ctx context.Context, ids []uint) (int64, int64, error) {
	if u.db == nil {
		return 0, 0, xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	if len(ids) == 0 {
		return 0, 0, nil
	}
	now := time.Now()
	var retired, cleared int64
	err := u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 角色绑定与用户直授清掉（软删）
		for _, table := range []string{"role_permissions", "rbac_user_permissions"} {
			res := tx.Exec(
				"UPDATE "+table+" SET deleted_at = ? "+
					"WHERE permission_id IN ? AND deleted_at IS NULL",
				now, ids,
			)
			if res.Error != nil {
				return res.Error
			}
			cleared += res.RowsAffected
		}
		// 页面入口引用解引用（先于行软删）：入口点随页面，指到被退役行即
		// 失去入口语义——置 0 与编辑面「未归属」同形态
		if err := tx.Exec(
			"UPDATE menus SET permission_id = 0, updated_at = ? "+
				"WHERE permission_id IN ? AND deleted_at IS NULL",
			now, ids,
		).Error; err != nil {
			return err
		}
		// 行软删（幂等：重复 id 或已软删行经 IN 命中与否不影响结果）
		res := tx.Delete(&model.Permission{}, ids)
		if res.Error != nil {
			return res.Error
		}
		retired = res.RowsAffected
		return nil
	})
	if err != nil {
		return 0, 0, wrapDBErr(err)
	}
	return retired, cleared, nil
}

// UpdateMenuIDIfUnresolved 仅当归属仍未解析（NULL）或悬空时改写，返回是否有
// 行被更新（守卫条件与 ListUnresolvedAPIPoints 同一判定——指向活菜单的行与
// 已钉 0 在并发下也不会被覆盖）。
func (u *permission) UpdateMenuIDIfUnresolved(ctx context.Context, id, menuID uint) (bool, error) {
	if u.db == nil {
		return false, xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	res := u.db.WithContext(ctx).
		Model(&model.Permission{}).
		Where("id = ? AND (menu_id IS NULL OR (menu_id <> 0 AND menu_id NOT IN (?)))", id, u.liveMenuIDs()).
		Update("menu_id", menuID)
	if res.Error != nil {
		return false, wrapDBErr(res.Error)
	}
	return res.RowsAffected > 0, nil
}

// UpdateMenuIDIfDangling 仅当归属悬空时改写，返回是否有行被更新（守卫不含
// NULL——页面入口点的 NULL 归属是设计态，不在此回填）。
func (u *permission) UpdateMenuIDIfDangling(ctx context.Context, id, menuID uint) (bool, error) {
	if u.db == nil {
		return false, xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	res := u.db.WithContext(ctx).
		Model(&model.Permission{}).
		Where("id = ? AND menu_id <> 0 AND menu_id NOT IN (?)", id, u.liveMenuIDs()).
		Update("menu_id", menuID)
	if res.Error != nil {
		return false, wrapDBErr(res.Error)
	}
	return res.RowsAffected > 0, nil
}

// permWriteFaultHook 权限点写的故障注入缝，仅测试设置：每次写执行前先咨询它
// （step=写名目），返回非 nil 即视为该写失败——用于验证同事务内先行写入随
// 事务回滚。生产代码不得设置。
var permWriteFaultHook func(step string) error

// 权限点写名目（故障注入缝的 step 标识）。
const writePermMenuID = "permission_menu_id" // 归属菜单写

// injectWriteFault 写前置的注入检查。
func injectWriteFault(step string) error {
	if permWriteFaultHook == nil {
		return nil
	}
	return permWriteFaultHook(step)
}

// Modify 名称/启停与归属菜单单事务写入（menuID 为 nil 不动归属）：任一写失败
// 整体回滚——名称/启停落库后归属写失败若半途返回，刚停用的权限点会按缓存继续
// 授权至 TTL 到期，且该路径上的缓存失效调用被跳过。
func (u *permission) Modify(ctx context.Context, id uint, title string, state int8, menuID *uint) error {
	if u.db == nil {
		return xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	if u.dao == nil {
		return xerror.New("rbac dao.permission: database connection " + DBName() + " unavailable")
	}
	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 名称与启停（显式列更新零值可写——state 落 0 合法）
		if err := u.dao.WithTx(tx).Update(ctx, id, &model.Permission{Title: title, State: state}, "title", "state"); err != nil {
			return wrapDBErr(err)
		}
		if menuID == nil {
			return nil
		}
		if err := injectWriteFault(writePermMenuID); err != nil {
			return err
		}
		if err := tx.Model(&model.Permission{}).
			Where("id = ?", id).
			Update("menu_id", *menuID).Error; err != nil {
			return wrapDBErr(err)
		}
		return nil
	})
}
