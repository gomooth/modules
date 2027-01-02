package dao

import (
	"context"
	"errors"
	"strings"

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
	// RolesOfUsers 批量取多用户的启用角色（软删与停用不计入；同一用户的角色
	// 按 id 升序；无角色用户无键，由调用方补空集条目）。
	RolesOfUsers(ctx context.Context, userIDs []uint) (map[uint][]model.Role, error)
	// SetScope 角色数据权限设置（data_scope+自定义部门集替换——跨 role 与
	// role_departments 事务原子）。
	SetScope(ctx context.Context, roleID uint, scope attr.DataScope, departmentIDs []uint) error
	// CreateRoleWithBindings 预置角色一次性建线（按名 Unscoped 存在即返 false
	// 不写；否则单事务建启用态角色 + 全部可解析的菜单绑定与权限点绑定）。
	// 两个解析回调在事务外执行（可能查库——事务内不得再从连接池取连接），
	// 未解析的引用跳过不阻断；nil 回调对应绑定集为空。
	CreateRoleWithBindings(ctx context.Context, seed model.RoleSeed, resolvePermission func(method, path string) (uint, bool), resolveMenu func(path string) (uint, bool)) (bool, error)
	// GrantPermissions 预置角色权限补授（只加不删）：按角色名定位未删角色，
	// 为清单中角色尚缺的权限点补绑定——已有绑定不重复、清单外既有绑定不动；
	// 软删绑定 = 管理员显式撤销的授权，命中的引用直接跳过（不复活、不新建、
	// 不计新增——(role_id, permission_id) 唯一索引含软删行，恰好挡住新建）。
	// refs 形态与 RoleSeed.Permissions 一致（"METHOD /path"），经 resolve 回调
	// 解析为权限点 id（回调在事务外执行——可能查库）；解析不到的引用跳过。
	// 角色不存在（含软删）→ (0, nil)。返回新增绑定条数。
	GrantPermissions(ctx context.Context, roleTitle string, refs []string, resolve func(method, path string) (uint, bool)) (added int, err error)
	// GrantMenus 预置角色菜单绑定补齐（只加不删；与 GrantPermissions 同形）：
	// 按角色名定位未删角色，为清单中角色尚缺的菜单绑定补行——已有绑定不重复、
	// 清单外既有绑定不动；软删绑定 = 管理员显式解绑，命中的引用直接跳过
	// （不复活、不新建、不计新增——(role_id, menu_id) 唯一索引含软删行，恰好
	// 挡住新建）。refs 形态与 RoleSeed.Menus 一致（菜单前端路由 path），经
	// resolve 回调解析为菜单 id（回调在事务外执行——可能查库）；解析不到的
	// 引用跳过。角色不存在（含软删）→ (0, nil)。返回新增绑定条数。
	GrantMenus(ctx context.Context, roleTitle string, refs []string, resolve func(path string) (uint, bool)) (added int, err error)
}

type role struct {
	db       *gorm.DB
	dao      dbrepo.IDAO[model.Role]
	searcher dbrepo.ISearcher[model.Role, filter.Role]
}

// NewRole 角色访问工厂（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewRole() IRole {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &role{}
	}
	result := &role{db: db}
	d, err := dbrepo.NewDAO[model.Role](db)
	if err != nil {
		return &role{}
	}
	s, err := dbrepo.NewSearcher[model.Role, filter.Role](db,
		dbrepo.WithFilterTransfer[model.Role, filter.Role](result.buildFilter),
		dbrepo.WithSortMapping[model.Role, filter.Role](result.getSortMapping()),
	)
	if err != nil {
		return &role{}
	}
	result.dao, result.searcher = d, s
	return result
}

func (u *role) First(ctx context.Context, id uint) (*model.Role, error) {
	if u.dao == nil {
		return nil, xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
	r, err := u.dao.First(ctx, id)
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return r, nil
}

// FirstByTitle 按角色名定位（种子按保留名幂等定位依据）。
func (u *role) FirstByTitle(ctx context.Context, title string) (*model.Role, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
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
	if u.db == nil {
		return nil, xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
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
	if u.db == nil {
		return xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
	err := u.db.WithContext(ctx).Unscoped().Model(&model.Role{}).
		Where("id = ?", id).
		Updates(map[string]any{"deleted_at": nil, "state": 1}).Error
	if err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *role) Create(ctx context.Context, r *model.Role) error {
	if u.dao == nil {
		return xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
	if err := u.dao.Create(ctx, r); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *role) Save(ctx context.Context, r *model.Role) error {
	if u.dao == nil {
		return xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
	if err := u.dao.Save(ctx, r); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *role) Delete(ctx context.Context, id uint) (int64, error) {
	if u.dao == nil {
		return 0, xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
	rows, err := u.dao.Delete(ctx, id)
	if err != nil {
		return 0, wrapDBErr(err)
	}
	return rows, nil
}

func (u *role) Update(ctx context.Context, id uint, r *model.Role, fields ...string) error {
	if u.dao == nil {
		return xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
	if err := u.dao.Update(ctx, id, r, fields...); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *role) Paginate(ctx context.Context, option dbquery.IQuery[filter.Role]) ([]*model.Role, uint, error) {
	if u.searcher == nil {
		return nil, 0, xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
	list, total, err := u.searcher.Paginate(ctx, option)
	if err != nil {
		return nil, 0, wrapDBErr(err)
	}
	return list, total, nil
}

// RolesOfUser 用户持有的启用角色（软删除与停用角色均不参与授权；按角色 id 升序）。
func (u *role) RolesOfUser(ctx context.Context, userID uint) ([]model.Role, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
	var roles []model.Role
	err := u.db.WithContext(ctx).
		Model(&model.Role{}).
		Joins("JOIN rbac_user_roles rur ON rur.role_id = roles.id AND rur.deleted_at IS NULL").
		Where("rur.user_id = ? AND roles.state = 1", userID).
		Order("roles.id ASC").
		Find(&roles).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return roles, nil
}

// RolesOfUsers 批量取多用户的启用角色（软删与停用不计入；同一用户的角色按
// id 升序）。返回按 user_id 分组的映射——无角色用户无键，由调用方补空集条目。
func (u *role) RolesOfUsers(ctx context.Context, userIDs []uint) (map[uint][]model.Role, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
	out := make(map[uint][]model.Role, len(userIDs))
	if len(userIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		model.Role
		UserID uint `gorm:"column:user_id"`
	}
	err := u.db.WithContext(ctx).
		Model(&model.Role{}).
		Select("roles.*, rur.user_id").
		Joins("JOIN rbac_user_roles rur ON rur.role_id = roles.id AND rur.deleted_at IS NULL").
		Where("rur.user_id IN ? AND roles.state = 1", userIDs).
		Order("roles.id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	for i := range rows {
		out[rows[i].UserID] = append(out[rows[i].UserID], rows[i].Role)
	}
	return out, nil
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

// IsUniqueViolation 唯一索引冲突的跨方言判定（错误文本小写归一后匹配：
// MySQL「Duplicate entry」、sqlite「UNIQUE constraint failed」、PostgreSQL
// 「duplicate key」与 SQLSTATE 标注「sqlstate 23505」——按标注整体匹配，
// 正文恰好含同一串数字的错误不误判）。用于唯一索引兜底并发窗口的业务码
// 归一——错误文案命不中即非唯一冲突，不误伤普通失败。
func IsUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate entry") ||
		strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "sqlstate 23505")
}

// SetScope 角色数据权限设置（事务原子）。
func (u *role) SetScope(ctx context.Context, roleID uint, scope attr.DataScope, departmentIDs []uint) error {
	if u.db == nil {
		return xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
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

// CreateRoleWithBindings 预置角色一次性建线（种子用）：按名 Unscoped 已存在
// （含停用/软删）返回 false 不写——绝不重置既有角色的授权、不复活被删角色；
// 不存在则单事务建角色（启用态）与全部可解析的菜单绑定、权限点绑定，返回
// true（角色与绑定同生同滚，不留「已建未绑」的半配置角色）。两类引用经回调
// 在事务外解析（回调可能查库——事务内不得再从连接池取连接）；缺行引用跳过
// 不阻断。数据范围未设取最窄（本部门——fail-secure 方向）；自定义范围（种子
// 不携带部门集，建出的角色看不到任何数据）、非法范围与空标题报参数错误。
func (u *role) CreateRoleWithBindings(ctx context.Context, seed model.RoleSeed, resolvePermission func(method, path string) (uint, bool), resolveMenu func(path string) (uint, bool)) (bool, error) {
	if u.db == nil {
		return false, xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
	if len(seed.Title) == 0 {
		return false, xerror.NewXCode(xcode.DBRequestParamError)
	}
	scope := seed.DataScope
	switch scope {
	case 0:
		scope = attr.DataScopeSelfDept
	case attr.DataScopeCustom:
		return false, xerror.NewXCode(xcode.DBRequestParamError)
	default:
		if _, err := attr.ParseDataScope(uint8(scope)); err != nil {
			return false, xerror.NewXCode(xcode.DBRequestParamError)
		}
	}
	menuIDs := resolveSeedMenuIDs(seed.Menus, resolveMenu)
	permIDs := resolveSeedPermissionIDs(seed.Permissions, resolvePermission)

	created := false
	err := u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cnt int64
		if err := tx.Unscoped().Model(&model.Role{}).Where("title = ?", seed.Title).Count(&cnt).Error; err != nil {
			return err
		}
		if cnt > 0 {
			return nil
		}
		role := &model.Role{Title: seed.Title, Remark: seed.Remark, State: 1, DataScope: scope}
		if err := tx.Create(role).Error; err != nil {
			return err
		}
		if len(menuIDs) > 0 {
			rows := make([]*model.RoleMenu, 0, len(menuIDs))
			for _, mid := range menuIDs {
				rows = append(rows, &model.RoleMenu{RoleID: role.ID, MenuID: mid})
			}
			if err := tx.Create(&rows).Error; err != nil {
				return err
			}
		}
		if len(permIDs) > 0 {
			rows := make([]*model.RolePermission, 0, len(permIDs))
			for _, pid := range permIDs {
				rows = append(rows, &model.RolePermission{RoleID: role.ID, PermissionID: pid})
			}
			if err := tx.Create(&rows).Error; err != nil {
				return err
			}
		}
		created = true
		return nil
	})
	if err != nil {
		return false, wrapDBErr(err)
	}
	return created, nil
}

// GrantPermissions 预置角色权限补授（命令 rbac:grant-preset-permissions 的
// 写路径；契约见 IRole.GrantPermissions）。引用解析在事务外（回调可能查库
// ——事务内不得再从连接池取连接），补缺在单事务内（现状集读与写入同事务）。
func (u *role) GrantPermissions(ctx context.Context, roleTitle string, refs []string, resolve func(method, path string) (uint, bool)) (int, error) {
	if u.db == nil {
		return 0, xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
	if len(roleTitle) == 0 {
		return 0, xerror.NewXCode(xcode.DBRequestParamError)
	}
	permIDs := resolveSeedPermissionIDs(refs, resolve)
	if len(permIDs) == 0 {
		return 0, nil
	}
	added := 0
	err := u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var role model.Role
		if err := tx.Where("title = ?", roleTitle).First(&role).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil // 角色不存在（含软删）：静默跳过，不报错不建行
			}
			return err
		}
		// 现状一次 Unscoped 读拆「活跃集 + 软删集」：软删绑定 = 管理员显式
		// 撤销的授权，补授不得静默加回——命中的 pid 直接跳过（不复活、
		// 不新建、不计新增；同键唯一索引含软删行，恰好挡住新建路径）
		var rows []model.RolePermission
		if err := tx.Unscoped().Model(&model.RolePermission{}).
			Where("role_id = ?", role.ID).
			Find(&rows).Error; err != nil {
			return err
		}
		have := make(map[uint]struct{}, len(rows))
		revoked := make(map[uint]struct{})
		for _, r := range rows {
			if r.DeletedAt.Valid {
				revoked[r.PermissionID] = struct{}{}
				continue
			}
			have[r.PermissionID] = struct{}{}
		}
		for _, pid := range permIDs {
			if _, ok := have[pid]; ok {
				continue
			}
			if _, ok := revoked[pid]; ok {
				continue
			}
			if err := tx.Create(&model.RolePermission{RoleID: role.ID, PermissionID: pid}).Error; err != nil {
				return err
			}
			added++
		}
		return nil
	})
	if err != nil {
		return 0, wrapDBErr(err)
	}
	return added, nil
}

// GrantMenus 预置角色菜单绑定补齐（命令 rbac:backfill-menus 的写路径；契约见
// IRole.GrantMenus）。与 GrantPermissions 同形：引用解析在事务外（回调可能查库
// ——事务内不得再从连接池取连接），补缺在单事务内（现状集读与写入同事务）。
func (u *role) GrantMenus(ctx context.Context, roleTitle string, refs []string, resolve func(path string) (uint, bool)) (int, error) {
	if u.db == nil {
		return 0, xerror.New("rbac dao.role: database connection " + DBName() + " unavailable")
	}
	if len(roleTitle) == 0 {
		return 0, xerror.NewXCode(xcode.DBRequestParamError)
	}
	menuIDs := resolveSeedMenuIDs(refs, resolve)
	if len(menuIDs) == 0 {
		return 0, nil
	}
	added := 0
	err := u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var role model.Role
		if err := tx.Where("title = ?", roleTitle).First(&role).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil // 角色不存在（含软删）：静默跳过，不报错不建行
			}
			return err
		}
		// 现状一次 Unscoped 读拆「活跃集 + 软删集」：软删绑定 = 管理员显式解绑
		// 的授权，补绑不得静默加回——命中的 menu_id 直接跳过（不复活、不新建、
		// 不计新增；同键唯一索引含软删行，恰好挡住新建路径）
		var rows []model.RoleMenu
		if err := tx.Unscoped().Model(&model.RoleMenu{}).
			Where("role_id = ?", role.ID).
			Find(&rows).Error; err != nil {
			return err
		}
		have := make(map[uint]struct{}, len(rows))
		unbound := make(map[uint]struct{})
		for _, r := range rows {
			if r.DeletedAt.Valid {
				unbound[r.MenuID] = struct{}{}
				continue
			}
			have[r.MenuID] = struct{}{}
		}
		for _, mid := range menuIDs {
			if _, ok := have[mid]; ok {
				continue
			}
			if _, ok := unbound[mid]; ok {
				continue
			}
			if err := tx.Create(&model.RoleMenu{RoleID: role.ID, MenuID: mid}).Error; err != nil {
				return err
			}
			added++
		}
		return nil
	})
	if err != nil {
		return 0, wrapDBErr(err)
	}
	return added, nil
}

// resolveSeedPermissionIDs 权限引用 → 权限点 id 集（去重保序；缺行与畸形引用
// 不计；回调 nil 则为空）。"METHOD /path" 以首个空格切分。
func resolveSeedPermissionIDs(refs []string, resolvePermission func(method, path string) (uint, bool)) []uint {
	if resolvePermission == nil {
		return nil
	}
	ids := make([]uint, 0, len(refs))
	for _, ref := range refs {
		method, path, ok := strings.Cut(ref, " ")
		if !ok {
			continue
		}
		if id, found := resolvePermission(method, path); found && id > 0 {
			ids = append(ids, id)
		}
	}
	return uniqueIDs(ids)
}

// resolveSeedMenuIDs 菜单引用 → 菜单行 id 集（去重保序；缺行与空引用不计；
// 回调 nil 则为空）。
func resolveSeedMenuIDs(refs []string, resolveMenu func(path string) (uint, bool)) []uint {
	if resolveMenu == nil {
		return nil
	}
	ids := make([]uint, 0, len(refs))
	for _, ref := range refs {
		if ref == "" {
			continue
		}
		if id, found := resolveMenu(ref); found && id > 0 {
			ids = append(ids, id)
		}
	}
	return uniqueIDs(ids)
}
