package dao

import (
	"context"

	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// IRbacUserPermission 用户-权限点直接绑定数据访问（账号直授权限：与角色授权
// 取并集；全量替换语义+直授集读）。
type IRbacUserPermission interface {
	Creates(ctx context.Context, rows []*model.RbacUserPermission) error
	// PermissionIDsOfUser 用户当前有效直授的权限点 id 集（升序；不看权限点启停）。
	PermissionIDsOfUser(ctx context.Context, userID uint) ([]uint, error)
	// ReplaceUserPermissionsGuarded 用户直授权限全量替换（事务原子：授权判定 →
	// 差集三段式+复活）。actorID=操作者：目标持 super 时非 super 操作者不得
	// 触碰；非 super 操作者只能新增自身持有的权限点（角色路径 ∪ 直授，不看
	// 启停；收回不受限）；请求的权限点须存在。superTitle 非空时启用保留角色守卫
	// （判定与写入同事务，行锁串行化）。
	ReplaceUserPermissionsGuarded(ctx context.Context, actorID, targetUserID uint, permissionIDs []uint, superTitle string) error
	// PrecheckReplaceUserPermissions 非事务预检：与 ReplaceUserPermissionsGuarded
	// 事务内判定出自同一判定函数、同一规则序（不加行锁），越界的请求不进事务
	// 即拒。结论不作为授权依据——预检与事务之间的状态变化由事务内复判兜底。
	PrecheckReplaceUserPermissions(ctx context.Context, actorID, targetUserID uint, permissionIDs []uint, superTitle string) error
}

type rbacUserPermission struct {
	db  *gorm.DB
	dao dbrepo.IDAO[model.RbacUserPermission]
}

// NewRbacUserPermission 用户-权限点直接绑定访问工厂（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewRbacUserPermission() IRbacUserPermission {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &rbacUserPermission{}
	}
	d, err := dbrepo.NewDAO[model.RbacUserPermission](db)
	if err != nil {
		return &rbacUserPermission{}
	}
	return &rbacUserPermission{db: db, dao: d}
}

func (u *rbacUserPermission) Creates(ctx context.Context, rows []*model.RbacUserPermission) error {
	if u.dao == nil {
		return xerror.New("rbac dao.rbacUserPermission: database connection " + DBName() + " unavailable")
	}
	if len(rows) == 0 {
		return nil
	}
	if err := u.dao.Creates(ctx, rows); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

// PermissionIDsOfUser 用户当前有效直授的权限点 id 集（软删直授不计入；升序）。
func (u *rbacUserPermission) PermissionIDsOfUser(ctx context.Context, userID uint) ([]uint, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.rbacUserPermission: database connection " + DBName() + " unavailable")
	}
	return txPermissionIDsOfUserDirect(u.db.WithContext(ctx), userID)
}

// txPermissionIDsOfUserDirect 用户当前有效直授的权限点 id 集（升序）。
func txPermissionIDsOfUserDirect(tx *gorm.DB, userID uint) ([]uint, error) {
	var ids []uint
	if err := tx.Model(&model.RbacUserPermission{}).
		Where("user_id = ?", userID).
		Order("permission_id ASC").
		Pluck("permission_id", &ids).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}

// ReplaceUserPermissionsGuarded 用户直授权限全量替换（事务原子；判定与写入同
// 事务——判定用的查询与绑定写入同事务，并发替换经现状行锁串行化后事务内重判）。
// 授权边界见 replaceUserPermissionsVerdict。
func (u *rbacUserPermission) ReplaceUserPermissionsGuarded(ctx context.Context, actorID, targetUserID uint, permissionIDs []uint, superTitle string) error {
	if u.db == nil {
		return xerror.New("rbac dao.rbacUserPermission: database connection " + DBName() + " unavailable")
	}
	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := replaceUserPermissionsVerdict(tx, actorID, targetUserID, permissionIDs, superTitle, true); err != nil {
			return err
		}
		return replaceJoinRows(tx, targetUserID, "user_id", permissionIDs,
			&model.RbacUserPermission{}, "permission_id",
			func(pid uint) any { return &model.RbacUserPermission{UserID: targetUserID, PermissionID: pid} })
	})
}

// PrecheckReplaceUserPermissions 非事务预检：replaceUserPermissionsVerdict 的
// 不加锁形态（注入缝不触发），规则序与读失败落向与事务内完全一致。
func (u *rbacUserPermission) PrecheckReplaceUserPermissions(ctx context.Context, actorID, targetUserID uint, permissionIDs []uint, superTitle string) error {
	if u.db == nil {
		return xerror.New("rbac dao.rbacUserPermission: database connection " + DBName() + " unavailable")
	}
	return replaceUserPermissionsVerdict(u.db.WithContext(ctx), actorID, targetUserID, permissionIDs, superTitle, false)
}

// replaceUserPermissionsVerdict 用户直授权限全量替换的授权边界判定——非事务
// 预检与事务内守卫的唯一规则来源（lock 语义见 boundaryReader）。
//
// 授权边界依序（每一步只收紧）：
//  1. 目标持 super 时非 super 操作者不得触碰（追加自己持有的权限点、纯收回同拒）；
//  2. 非 super 操作者只能新增自身持有的权限点（新增 ⊆ 持有集；收回不受限）；
//  3. 权限点存在（软删视同不存在；不看启停——启停属授权口径，不属存在性）。
//
// 边界读失败的落向是安全语义：目标侧 super 判定出错按「持 super」论，
// 操作者判定出错按「非 super」论，持有集读错按空集论——读失败只收紧；
// 保留角色定位出错、现状集与存在性读错中止（上抛）。
func replaceUserPermissionsVerdict(db *gorm.DB, actorID, targetUserID uint, permissionIDs []uint, superTitle string, lock bool) error {
	r := boundaryReader{db: db, lock: lock}
	superID, err := r.superRoleID(superTitle)
	if err != nil {
		return err
	}
	targetHasSuper, err := r.isSuper(targetUserID, superID)
	if err != nil {
		targetHasSuper = true
	}
	actorSuper, err := r.isSuper(actorID, superID)
	if err != nil {
		actorSuper = false
	}
	if targetHasSuper && !actorSuper {
		return xerror.NewXCode(ecode.RoleSuperPrivilegeRequired)
	}
	if !actorSuper {
		held, err := r.permissionIDsOfUserHeld(actorID)
		if err != nil {
			held = nil
		}
		// 现状集（事务路径锁定读：当前读，不吃事务快照旧值）
		var current []uint
		if err := r.locking()(r.db.Model(&model.RbacUserPermission{}).Where("user_id = ?", targetUserID)).
			Pluck("permission_id", &current).Error; err != nil {
			return wrapDBErr(err)
		}
		if _, hit := FirstNotIn(AddedIDs(current, permissionIDs), held); hit {
			return xerror.NewXCode(ecode.AuthorizationExceedsActor)
		}
	}
	return ensurePermissionsExist(r.db, permissionIDs)
}
