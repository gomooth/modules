package dao

import (
	"context"
	"errors"

	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// IRbacUserRole 用户-角色绑定数据访问（全量替换语义+角色持有者扇出+授权边界读）。
type IRbacUserRole interface {
	Creates(ctx context.Context, urs []*model.RbacUserRole) error
	// ReplaceUserRoles 用户-角色全量替换（事务原子：授权守卫→存在性校验→
	// 差集三段式+复活）。actorID=操作者：非 super 操作者不得授 super、不得
	// 改动 super 持有人的角色集、只能授自己持有的角色；任何操作者不得移除
	// 自己的 super 角色。superTitle 非空时启用保留角色守卫（判定与写入同事务）。
	ReplaceUserRoles(ctx context.Context, actorID, targetUserID uint, roleIDs []uint, superTitle string) error
	// BindFirstOrCreate 幂等绑定（只认有效绑定——返回是否新建/复活）。
	BindFirstOrCreate(ctx context.Context, userID, roleID uint) (bool, error)
	// DeleteByUser 清空用户的全部角色绑定（软删；PUT 全量替换的前半段）。
	DeleteByUser(ctx context.Context, userID uint) error
	// UserIDsOfRole 角色的全部持有者（权限缓存失效扇出）。
	UserIDsOfRole(ctx context.Context, roleID uint) ([]uint, error)
	// IsSuper 用户是否为有效 super 持有人（启用保留角色+有效绑定；非事务读，
	// service 预检用——事务内复判为准）。
	IsSuper(ctx context.Context, userID uint, superTitle string) (bool, error)
	// RolesOfUserHeld 用户持有的启用角色 id 集（有效绑定+启用角色）。
	RolesOfUserHeld(ctx context.Context, userID uint) ([]uint, error)
	// RoleIDsOfUser 用户当前有效绑定的角色 id 集（不看角色启停——授权范围
	// 判定的现状集）。
	RoleIDsOfUser(ctx context.Context, userID uint) ([]uint, error)
}

type rbacUserRole struct {
	db  *gorm.DB
	dao dbrepo.IDAO[model.RbacUserRole]
}

// NewRbacUserRole 用户-角色绑定访问工厂。
func NewRbacUserRole() IRbacUserRole {
	db, _ := global.Database().Get(DBName())
	d, _ := dbrepo.NewDAO[model.RbacUserRole](db)
	return &rbacUserRole{db: db, dao: d}
}

func (u *rbacUserRole) Creates(ctx context.Context, urs []*model.RbacUserRole) error {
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
	if err := u.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Delete(&model.RbacUserRole{}).Error; err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *rbacUserRole) UserIDsOfRole(ctx context.Context, roleID uint) ([]uint, error) {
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

// ReplaceUserRoles 用户-角色全量替换（事务原子；守卫全部在事务内先行——
// 判定用的查询与绑定写入同事务，并发换绑经行锁串行化后事务内重判）。
//
// 授权边界依序（ARBAC：谁能分配角色；每一步只收紧）：
//  1. 最后持有人守卫（ensureSuperHolderPreserved，行锁串行化）；
//  2. 非 super 操作者不得授 super、不得改动 super 持有人的角色集；
//  3. 任何操作者不得移除自己的 super 角色；
//  4. 非 super 操作者只能授自己持有的角色（新增 ⊆ 持有集；收回不受限）。
//
// 边界读失败的落向是安全语义：目标侧 super 判定出错按「持 super」论，
// 操作者判定出错按「非 super」论，持有集读错按空集论——读失败只收紧。
func (u *rbacUserRole) ReplaceUserRoles(ctx context.Context, actorID, targetUserID uint, roleIDs []uint, superTitle string) error {
	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		superID, err := txSuperRoleID(tx, superTitle)
		if err != nil {
			return err
		}
		if err := ensureSuperHolderPreserved(tx, targetUserID, roleIDs, superTitle); err != nil {
			return err
		}
		targetHasSuper, err := txIsSuper(tx, targetUserID, superID)
		if err != nil {
			targetHasSuper = true
		}
		grantSuper := superID > 0 && containsID(roleIDs, superID)
		actorSuper, err := txIsSuper(tx, actorID, superID)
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
			held, err := txRolesOfUserHeld(tx, actorID)
			if err != nil {
				held = nil
			}
			current, err := txCurrentRoleIDs(tx, targetUserID)
			if err != nil {
				return err
			}
			if _, hit := firstNotIn(addedIDs(current, roleIDs), held); hit {
				return xerror.NewXCode(ecode.RoleGrantExceedsActor)
			}
		}
		if dedup := uniqueIDs(roleIDs); len(dedup) > 0 {
			var cnt int64
			if err := tx.Model(&model.Role{}).Where("id IN ?", dedup).Count(&cnt).Error; err != nil {
				return wrapDBErr(err)
			}
			if cnt != int64(len(dedup)) {
				return xerror.NewXCode(ecode.RolesNotFound)
			}
		}
		return replaceJoinRows(tx, targetUserID, "user_id", roleIDs,
			&model.RbacUserRole{}, "role_id",
			func(rid uint) any { return &model.RbacUserRole{UserID: targetUserID, RoleID: rid} })
	})
}

// ensureSuperHolderPreserved 换绑守卫（调用方已在事务内）：保留角色行
// 锁定读（FOR UPDATE——并发换绑在角色行锁上串行化）→ 持有人锁定读
// （当前读取最新已提交值，不吃事务快照旧值）→ 目标用户是唯一有效持有人
// 且新角色集不含保留角色时拒绝。保留角色不存在或非启用态不设防
// （有效持有人计数口径）。
func ensureSuperHolderPreserved(tx *gorm.DB, userID uint, roleIDs []uint, superTitle string) error {
	if superTitle == "" {
		return nil
	}
	locking := func(q *gorm.DB) *gorm.DB {
		switch tx.Dialector.Name() {
		case "mysql", "postgres":
			return q.Clauses(clause.Locking{Strength: "UPDATE"})
		default:
			// 其余驱动（sqlite 等）写事务本身串行化，不加行锁子句
			return q
		}
	}

	var super model.Role
	if err := locking(tx.Model(&model.Role{}).Where("title = ?", superTitle)).First(&super).Error; err != nil {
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
	if err := locking(tx.Model(&model.RbacUserRole{}).Where("role_id = ?", super.ID)).Pluck("user_id", &holders).Error; err != nil {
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
