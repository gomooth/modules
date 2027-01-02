package dao

import (
	"context"
	"errors"

	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// IRbacUserRole 用户-角色绑定数据访问（全量替换语义+角色持有者扇出+授权边界读）。
type IRbacUserRole interface {
	Creates(ctx context.Context, urs []*model.RbacUserRole) error
	// ReplaceUserRoles 用户-角色全量替换（事务原子：授权判定→差集三段式+复活）。
	// actorID=操作者：非 super 操作者不得授 super、不得改动 super 持有人的角色集、
	// 只能授自己持有的角色；任何操作者不得移除自己的 super 角色；请求的角色须
	// 存在。superTitle 非空时启用保留角色守卫（判定与写入同事务，行锁串行化）。
	ReplaceUserRoles(ctx context.Context, actorID, targetUserID uint, roleIDs []uint, superTitle string) error
	// PrecheckReplaceUserRoles 非事务预检：与 ReplaceUserRoles 事务内判定出自同一
	// 判定函数、同一规则序（不加行锁），越界的请求不进事务即拒。结论不作为
	// 授权依据——预检与事务之间的状态变化由事务内复判兜底。
	PrecheckReplaceUserRoles(ctx context.Context, actorID, targetUserID uint, roleIDs []uint, superTitle string) error
	// BindFirstOrCreate 幂等绑定（只认有效绑定——返回是否新建/复活）。
	BindFirstOrCreate(ctx context.Context, userID, roleID uint) (bool, error)
	// DeleteByUser 清空用户的全部角色绑定（软删；PUT 全量替换的前半段）。
	DeleteByUser(ctx context.Context, userID uint) error
	// UserIDsOfRole 角色的全部持有者（权限缓存失效扇出）。
	UserIDsOfRole(ctx context.Context, roleID uint) ([]uint, error)
	// RoleIDsOfUser 用户当前有效绑定的角色 id 集（不看角色启停；非事务裸读——
	// 审计快照的现状集）。
	RoleIDsOfUser(ctx context.Context, userID uint) ([]uint, error)
}

type rbacUserRole struct {
	db  *gorm.DB
	dao dbrepo.IDAO[model.RbacUserRole]
}

// NewRbacUserRole 用户-角色绑定访问工厂（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewRbacUserRole() IRbacUserRole {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &rbacUserRole{}
	}
	d, err := dbrepo.NewDAO[model.RbacUserRole](db)
	if err != nil {
		return &rbacUserRole{}
	}
	return &rbacUserRole{db: db, dao: d}
}

func (u *rbacUserRole) Creates(ctx context.Context, urs []*model.RbacUserRole) error {
	if u.dao == nil {
		return xerror.New("rbac dao.rbacUserRole: database connection " + DBName() + " unavailable")
	}
	if len(urs) == 0 {
		return nil
	}
	if err := u.dao.Creates(ctx, urs); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

// BindFirstOrCreate 幂等绑定：只认有效绑定（deleted_at IS NULL——软删行
// 不算存在，授权链也不认它）；软删行占用 (user_id, role_id) 唯一索引，
// 重建走复活软删行。返回是否发生新建/复活。
func (u *rbacUserRole) BindFirstOrCreate(ctx context.Context, userID, roleID uint) (bool, error) {
	if u.db == nil {
		return false, xerror.New("rbac dao.rbacUserRole: database connection " + DBName() + " unavailable")
	}
	var row model.RbacUserRole
	err := u.db.WithContext(ctx).Unscoped().
		Where("user_id = ? AND role_id = ?", userID, roleID).
		First(&row).Error
	switch {
	case err == nil:
		if !row.DeletedAt.Valid {
			return false, nil
		}
		if uerr := u.db.WithContext(ctx).Unscoped().Model(&model.RbacUserRole{}).
			Where("id = ?", row.ID).Update("deleted_at", nil).Error; uerr != nil {
			return false, wrapDBErr(uerr)
		}
		return true, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		if cerr := u.db.WithContext(ctx).Create(&model.RbacUserRole{UserID: userID, RoleID: roleID}).Error; cerr != nil {
			return false, wrapDBErr(cerr)
		}
		return true, nil
	default:
		return false, wrapDBErr(err)
	}
}

func (u *rbacUserRole) DeleteByUser(ctx context.Context, userID uint) error {
	if u.db == nil {
		return xerror.New("rbac dao.rbacUserRole: database connection " + DBName() + " unavailable")
	}
	if err := u.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Delete(&model.RbacUserRole{}).Error; err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *rbacUserRole) UserIDsOfRole(ctx context.Context, roleID uint) ([]uint, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.rbacUserRole: database connection " + DBName() + " unavailable")
	}
	var ids []uint
	err := u.db.WithContext(ctx).
		Model(&model.RbacUserRole{}).
		Where("role_id = ?", roleID).
		Pluck("user_id", &ids).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}

// ReplaceUserRoles 用户-角色全量替换（事务原子；判定与写入同事务——判定用的
// 查询与绑定写入同事务，并发换绑经行锁串行化后事务内重判）。授权边界见
// replaceUserRolesVerdict。
func (u *rbacUserRole) ReplaceUserRoles(ctx context.Context, actorID, targetUserID uint, roleIDs []uint, superTitle string) error {
	if u.db == nil {
		return xerror.New("rbac dao.rbacUserRole: database connection " + DBName() + " unavailable")
	}
	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := replaceUserRolesVerdict(tx, actorID, targetUserID, roleIDs, superTitle, true); err != nil {
			return err
		}
		return replaceJoinRows(tx, targetUserID, "user_id", roleIDs,
			&model.RbacUserRole{}, "role_id",
			func(rid uint) any { return &model.RbacUserRole{UserID: targetUserID, RoleID: rid} })
	})
}

// PrecheckReplaceUserRoles 非事务预检：replaceUserRolesVerdict 的不加锁形态
// （注入缝不触发），规则序与读失败落向与事务内完全一致。
func (u *rbacUserRole) PrecheckReplaceUserRoles(ctx context.Context, actorID, targetUserID uint, roleIDs []uint, superTitle string) error {
	if u.db == nil {
		return xerror.New("rbac dao.rbacUserRole: database connection " + DBName() + " unavailable")
	}
	return replaceUserRolesVerdict(u.db.WithContext(ctx), actorID, targetUserID, roleIDs, superTitle, false)
}

// replaceUserRolesVerdict 用户-角色全量替换的授权边界判定——非事务预检与事务
// 内守卫的唯一规则来源（lock 语义见 boundaryReader）。
//
// 授权边界依序（ARBAC：谁能分配角色；每一步只收紧）：
//  1. 最后持有人守卫（ensureSuperHolderPreserved）；
//  2. 非 super 操作者不得授 super、不得改动 super 持有人的角色集；
//  3. 任何操作者不得移除自己的 super 角色；
//  4. 非 super 操作者只能授自己持有的角色（新增 ⊆ 持有集；收回不受限）；
//  5. 请求的角色存在。
//
// 边界读失败的落向是安全语义：目标侧 super 判定出错按「持 super」论，
// 操作者判定出错按「非 super」论，持有集读错按空集论——读失败只收紧；
// 保留角色定位、持有人与现状集读错、存在性读错中止（上抛）。
func replaceUserRolesVerdict(db *gorm.DB, actorID, targetUserID uint, roleIDs []uint, superTitle string, lock bool) error {
	r := boundaryReader{db: db, lock: lock}
	superID, err := r.superRoleID(superTitle)
	if err != nil {
		return err
	}
	if err := r.ensureSuperHolderPreserved(targetUserID, roleIDs, superTitle); err != nil {
		return err
	}
	targetHasSuper, err := r.isSuper(targetUserID, superID)
	if err != nil {
		targetHasSuper = true
	}
	grantSuper := superID > 0 && containsID(roleIDs, superID)
	actorSuper, err := r.isSuper(actorID, superID)
	if err != nil {
		actorSuper = false
	}
	if (grantSuper || targetHasSuper) && !actorSuper {
		return xerror.NewXCode(ecode.RoleSuperPrivilegeRequired)
	}
	if actorID == targetUserID && targetHasSuper && !grantSuper {
		return xerror.NewXCode(ecode.RoleSelfSuperRevokeDenied)
	}
	if !actorSuper {
		held, err := r.rolesOfUserHeld(actorID)
		if err != nil {
			held = nil
		}
		current, err := r.currentRoleIDs(targetUserID)
		if err != nil {
			return err
		}
		if _, hit := FirstNotIn(AddedIDs(current, roleIDs), held); hit {
			return xerror.NewXCode(ecode.RoleGrantExceedsActor)
		}
	}
	return ensureRolesExist(r.db, roleIDs)
}

// ensureSuperHolderPreserved 换绑守卫：保留角色行读（事务路径锁定读——并发
// 换绑在角色行锁上串行化）→ 持有人读（事务路径当前读，不吃事务快照旧值）→
// 目标用户是唯一有效持有人且新角色集不含保留角色时拒绝。保留角色不存在或
// 非启用态不设防（有效持有人计数口径）。
func (r boundaryReader) ensureSuperHolderPreserved(userID uint, roleIDs []uint, superTitle string) error {
	if superTitle == "" {
		return nil
	}
	locking := r.locking()

	var super model.Role
	if err := locking(r.db.Model(&model.Role{}).Where("title = ?", superTitle)).First(&super).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// 保留角色行不存在：无有效持有人可失——换绑照常走
			return nil
		}
		return wrapDBErr(err)
	}
	if super.State != 1 {
		return nil
	}
	var holders []uint
	if err := locking(r.db.Model(&model.RbacUserRole{}).Where("role_id = ?", super.ID)).Pluck("user_id", &holders).Error; err != nil {
		return wrapDBErr(err)
	}
	isHolder := false
	for _, uid := range holders {
		if uid == userID {
			isHolder = true
		}
	}
	if !isHolder || len(holders) > 1 {
		return nil
	}
	for _, id := range uniqueIDs(roleIDs) {
		if id == super.ID {
			return nil
		}
	}
	return xerror.NewXCode(ecode.SuperHolderProtected)
}
