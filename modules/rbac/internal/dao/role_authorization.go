package dao

import (
	"context"
	"errors"
	"slices"

	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// AuthorizationSnapshot 角色授权快照：当前有效绑定的菜单 id 集与权限点 id 集
// （各升序；空集为非 nil 空切片）。
type AuthorizationSnapshot struct {
	MenuIDs       []uint
	PermissionIDs []uint
}

// IRoleAuthorization 角色授权数据访问（菜单绑定与权限点绑定合并读写）。
type IRoleAuthorization interface {
	// AuthorizationOfRole 角色当前有效绑定的菜单 id 集与权限点 id 集（各升序）。
	AuthorizationOfRole(ctx context.Context, roleID uint) (AuthorizationSnapshot, error)
	// ReplaceAuthorizationGuarded 角色授权全量替换（事务原子：判定全部先行，
	// 判定读与写入同事务——并发替换经角色行锁串行化后事务内重判）。
	// actorID=操作者：非 super 操作者只能新增自身持有的权限点（收回不受限）；
	// 保留角色 super 的授权不可替换。superTitle 非空时启用保留角色守卫。
	//
	// 守卫依序（每步只收紧）：
	//  1. 角色存在；保留角色 super 受保护；
	//  2. 非 super 操作者新增的权限点须在自身持有集内（角色路径 ∪ 直授的有效持有）；
	//  3. 菜单存在（软删菜单视同不存在）；
	//  4. 入口点不变量：所选页面的入口权限点须在权限点集内（目录与无入口页面
	//     不受约束；不看菜单启停）；
	//  5. 权限点存在。
	//
	// 边界读失败的落向是安全语义：操作者 super 判定出错按「非 super」论，
	// 持有集读错按空集论——读失败只收紧；保留角色定位出错中止事务。
	ReplaceAuthorizationGuarded(ctx context.Context, actorID, roleID uint, menuIDs, permissionIDs []uint, superTitle string) error
	// PrecheckReplaceAuthorization 非事务预检：与 ReplaceAuthorizationGuarded
	// 事务内判定出自同一判定函数、同一规则序（不加行锁），越界的请求不进事务
	// 即拒。结论不作为授权依据——预检与事务之间的状态变化由事务内复判兜底。
	PrecheckReplaceAuthorization(ctx context.Context, actorID, roleID uint, menuIDs, permissionIDs []uint, superTitle string) error
}

type roleAuthorization struct {
	db *gorm.DB
}

// NewRoleAuthorization 角色授权访问工厂（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewRoleAuthorization() IRoleAuthorization {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &roleAuthorization{}
	}
	return &roleAuthorization{db: db}
}

// AuthorizationOfRole 角色当前有效绑定的菜单 id 集与权限点 id 集（各升序）。
func (u *roleAuthorization) AuthorizationOfRole(ctx context.Context, roleID uint) (AuthorizationSnapshot, error) {
	if u.db == nil {
		return AuthorizationSnapshot{}, xerror.New("rbac dao.roleAuthorization: database connection " + DBName() + " unavailable")
	}
	db := u.db.WithContext(ctx)
	menuIDs, err := txMenuIDsOfRole(db, roleID)
	if err != nil {
		return AuthorizationSnapshot{}, err
	}
	permissionIDs, err := txPermissionIDsOfRole(db, roleID)
	if err != nil {
		return AuthorizationSnapshot{}, err
	}
	slices.Sort(menuIDs)
	slices.Sort(permissionIDs)
	return AuthorizationSnapshot{MenuIDs: menuIDs, PermissionIDs: permissionIDs}, nil
}

// ReplaceAuthorizationGuarded 角色授权全量替换（事务原子；判定在事务内先行——
// 角色行锁定读让并发替换在同一角色上串行化，判定读与写入同事务）。授权边界见
// replaceAuthorizationVerdict。
func (u *roleAuthorization) ReplaceAuthorizationGuarded(ctx context.Context, actorID, roleID uint, menuIDs, permissionIDs []uint, superTitle string) error {
	if u.db == nil {
		return xerror.New("rbac dao.roleAuthorization: database connection " + DBName() + " unavailable")
	}
	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := replaceAuthorizationVerdict(tx, actorID, roleID, menuIDs, permissionIDs, superTitle, true); err != nil {
			return err
		}
		if err := replaceJoinRows(tx, roleID, "role_id", menuIDs, &model.RoleMenu{}, "menu_id",
			func(mid uint) any { return &model.RoleMenu{RoleID: roleID, MenuID: mid} }); err != nil {
			return err
		}
		return replaceJoinRows(tx, roleID, "role_id", permissionIDs, &model.RolePermission{}, "permission_id",
			func(pid uint) any { return &model.RolePermission{RoleID: roleID, PermissionID: pid} })
	})
}

// PrecheckReplaceAuthorization 非事务预检：replaceAuthorizationVerdict 的不加锁
// 形态（注入缝不触发），规则序与读失败落向与事务内完全一致。
func (u *roleAuthorization) PrecheckReplaceAuthorization(ctx context.Context, actorID, roleID uint, menuIDs, permissionIDs []uint, superTitle string) error {
	if u.db == nil {
		return xerror.New("rbac dao.roleAuthorization: database connection " + DBName() + " unavailable")
	}
	return replaceAuthorizationVerdict(u.db.WithContext(ctx), actorID, roleID, menuIDs, permissionIDs, superTitle, false)
}

// replaceAuthorizationVerdict 角色授权全量替换的授权边界判定——非事务预检与
// 事务内守卫的唯一规则来源（lock 语义见 boundaryReader）。规则序与读失败落向
// 见 IRoleAuthorization.ReplaceAuthorizationGuarded。
func replaceAuthorizationVerdict(db *gorm.DB, actorID, roleID uint, menuIDs, permissionIDs []uint, superTitle string, lock bool) error {
	r := boundaryReader{db: db, lock: lock}
	locking := r.locking()

	var role model.Role
	if err := locking(r.db.Model(&model.Role{}).Where("id = ?", roleID)).First(&role).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return xerror.NewXCode(ecode.RolesNotFound)
		}
		return wrapDBErr(err)
	}
	if superTitle != "" && role.Title == superTitle {
		return xerror.NewXCode(ecode.RoleSuperProtected)
	}
	superID, err := r.superRoleID(superTitle)
	if err != nil {
		return err
	}
	actorSuper, err := r.isSuper(actorID, superID)
	if err != nil {
		actorSuper = false
	}
	if !actorSuper {
		held, err := r.permissionIDsOfUserHeld(actorID)
		if err != nil {
			held = nil
		}
		// 现状集（事务路径锁定读：当前读，不吃事务快照旧值）
		var current []uint
		if err := locking(r.db.Model(&model.RolePermission{}).Where("role_id = ?", roleID)).
			Pluck("permission_id", &current).Error; err != nil {
			return wrapDBErr(err)
		}
		if _, hit := FirstNotIn(AddedIDs(current, permissionIDs), held); hit {
			return xerror.NewXCode(ecode.AuthorizationExceedsActor)
		}
	}

	// 菜单存在性与入口点不变量取自同一次读（事务路径锁定读）：所选菜单行即
	// 判定依据，软删菜单不入结果（软删视同不存在）。
	menuDedup := uniqueIDs(menuIDs)
	var menus []model.Menu
	if len(menuDedup) > 0 {
		if err := locking(r.db.Model(&model.Menu{}).Select("id", "type", "permission_id").
			Where("id IN ?", menuDedup)).Find(&menus).Error; err != nil {
			return wrapDBErr(err)
		}
	}
	if len(menus) != len(menuDedup) {
		return xerror.NewXCode(ecode.MenusNotFound)
	}
	for i := range menus {
		if menus[i].Type == attr.MenuTypePage && menus[i].PermissionID > 0 &&
			!containsID(permissionIDs, menus[i].PermissionID) {
			return xerror.NewXCode(ecode.MenuEntryPermissionRequired)
		}
	}
	return ensurePermissionsExist(r.db, permissionIDs)
}

// txMenuIDsOfRole 角色当前有效绑定的菜单 id 集。
func txMenuIDsOfRole(tx *gorm.DB, roleID uint) ([]uint, error) {
	var ids []uint
	if err := tx.Model(&model.RoleMenu{}).Where("role_id = ?", roleID).
		Pluck("menu_id", &ids).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}

// txPermissionIDsOfRole 角色当前有效绑定的权限点 id 集。
func txPermissionIDsOfRole(tx *gorm.DB, roleID uint) ([]uint, error) {
	var ids []uint
	if err := tx.Model(&model.RolePermission{}).Where("role_id = ?", roleID).
		Pluck("permission_id", &ids).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}
