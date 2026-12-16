package dao

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"server-api/modules/rbac/internal/model"
)

// 授权边界读的名目（故障注入缝的 read 标识）。
const (
	readSuperRole     = "super_role"     // 保留角色定位
	readIsSuper       = "is_super"       // 用户 super 判定
	readRolesHeld     = "roles_held"     // 持有角色集
	readCurrentRoles  = "current_roles"  // 现状绑定集
	readPermissionIDs = "permission_ids" // 经角色路径的权限点集
)

// txFaultHook 边界读的故障注入缝，仅测试设置：每次边界读执行前先咨询它
// （read=读名目，userID=读的主体），返回非 nil 即视为该读失败——用于验证
// 读失败的落向。生产代码不得设置。
var txFaultHook func(tx *gorm.DB, read string, userID uint) error

// injectFault 边界读前置的注入检查。
func injectFault(tx *gorm.DB, read string, userID uint) error {
	if txFaultHook == nil {
		return nil
	}
	return txFaultHook(tx, read, userID)
}

// txSuperRoleID 按标题定位保留角色 id；不存在返回 0。启用态不在此判定——
// 是否「有效 super」由 txIsSuper 按「启用角色 + 有效绑定」口径判定。
func txSuperRoleID(tx *gorm.DB, superTitle string) (uint, error) {
	if superTitle == "" {
		return 0, nil
	}
	if err := injectFault(tx, readSuperRole, 0); err != nil {
		return 0, err
	}
	var ids []uint
	if err := tx.Model(&model.Role{}).Where("title = ?", superTitle).Pluck("id", &ids).Error; err != nil {
		return 0, wrapDBErr(err)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	return ids[0], nil
}

// txIsSuper 用户是否为有效 super 持有人：保留角色启用 + 有效绑定。
// superRoleID <= 0 恒否（保留角色不存在即无人是 super）。
func txIsSuper(tx *gorm.DB, userID, superRoleID uint) (bool, error) {
	if superRoleID <= 0 {
		return false, nil
	}
	if err := injectFault(tx, readIsSuper, userID); err != nil {
		return false, err
	}
	var cnt int64
	if err := tx.Model(&model.RbacUserRole{}).
		Joins("JOIN roles r ON r.id = rbac_user_roles.role_id AND r.state = 1 AND r.deleted_at IS NULL").
		Where("rbac_user_roles.user_id = ? AND rbac_user_roles.role_id = ? AND rbac_user_roles.deleted_at IS NULL",
			userID, superRoleID).
		Count(&cnt).Error; err != nil {
		return false, wrapDBErr(err)
	}
	return cnt > 0, nil
}

// txRolesOfUserHeld 用户持有的启用角色 id 集（有效绑定 + 启用角色；软删绑定、
// 停用与软删角色均不计入，升序）——非 super 操作者的授予范围上界。
func txRolesOfUserHeld(tx *gorm.DB, userID uint) ([]uint, error) {
	if err := injectFault(tx, readRolesHeld, userID); err != nil {
		return nil, err
	}
	var ids []uint
	if err := tx.Model(&model.Role{}).
		Joins("JOIN rbac_user_roles rur ON rur.role_id = roles.id AND rur.deleted_at IS NULL").
		Where("rur.user_id = ? AND roles.state = 1 AND roles.deleted_at IS NULL", userID).
		Order("roles.id ASC").
		Pluck("roles.id", &ids).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}

// txPermissionIDsOfUserHeld 用户经角色路径持有的权限点 id 集（有效绑定 + 启用
// 角色 + 有效关联；不看权限点启停）。直接授权表接入后在此并上直授分支。
func txPermissionIDsOfUserHeld(tx *gorm.DB, userID uint) ([]uint, error) {
	if err := injectFault(tx, readPermissionIDs, userID); err != nil {
		return nil, err
	}
	var ids []uint
	if err := tx.Model(&model.Permission{}).
		Distinct().
		Joins("JOIN role_permissions rp ON rp.permission_id = permissions.id AND rp.deleted_at IS NULL").
		Joins("JOIN rbac_user_roles rur ON rur.role_id = rp.role_id AND rur.deleted_at IS NULL").
		Joins("JOIN roles r ON r.id = rur.role_id AND r.state = 1 AND r.deleted_at IS NULL").
		Where("rur.user_id = ? AND permissions.deleted_at IS NULL", userID).
		Pluck("permissions.id", &ids).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}

// txCurrentRoleIDs 用户当前有效绑定的角色 id 集（不看角色启停——授权范围按
// 「现状集 → 请求集」的新增判定，已绑定的角色不构成新增）。
func txCurrentRoleIDs(tx *gorm.DB, userID uint) ([]uint, error) {
	if err := injectFault(tx, readCurrentRoles, userID); err != nil {
		return nil, err
	}
	var ids []uint
	if err := tx.Model(&model.RbacUserRole{}).
		Where("user_id = ?", userID).
		Order("role_id ASC").
		Pluck("role_id", &ids).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}

// AddedIDs 请求集 − 现状集（去重，按请求顺序保序）——本次真正新增的 id。
// 授予范围判定只约束新增（收回不受限）；service 预检与事务内守卫共用。
func AddedIDs(current, requested []uint) []uint {
	cur := make(map[uint]struct{}, len(current))
	for _, id := range current {
		cur[id] = struct{}{}
	}
	added := make([]uint, 0, len(requested))
	seen := make(map[uint]struct{}, len(requested))
	for _, id := range requested {
		if _, ok := cur[id]; ok {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		added = append(added, id)
	}
	return added
}

// FirstNotIn 候选集中首个不在持有集内的 id（候选集有序→按序判定）。
func FirstNotIn(candidates, held []uint) (uint, bool) {
	if len(candidates) == 0 {
		return 0, false
	}
	heldSet := make(map[uint]struct{}, len(held))
	for _, id := range held {
		heldSet[id] = struct{}{}
	}
	for _, id := range candidates {
		if _, ok := heldSet[id]; !ok {
			return id, true
		}
	}
	return 0, false
}

// containsID id 集合包含判定。
func containsID(ids []uint, id uint) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

// rowLocking 按方言返回行级写锁子句包装（FOR UPDATE——当前读：读最新已提交值、
// 并发写在锁定行上串行化）；其余驱动（sqlite 等）写事务本身串行化，不加子句。
// 返回的包装作用于查询链末（finisher 之前）。
func rowLocking(tx *gorm.DB) func(*gorm.DB) *gorm.DB {
	return func(q *gorm.DB) *gorm.DB {
		switch tx.Dialector.Name() {
		case "mysql", "postgres":
			return q.Clauses(clause.Locking{Strength: "UPDATE"})
		default:
			return q
		}
	}
}

// IsSuper 用户是否为有效 super 持有人（启用保留角色 + 有效绑定；非事务读，
// service 预检用——事务内以 txIsSuper 复判为准）。保留角色不存在返 false。
func (u *rbacUserRole) IsSuper(ctx context.Context, userID uint, superTitle string) (bool, error) {
	db := u.db.WithContext(ctx)
	superID, err := txSuperRoleID(db, superTitle)
	if err != nil {
		return false, err
	}
	return txIsSuper(db, userID, superID)
}

// RolesOfUserHeld 用户持有的启用角色 id 集（非事务读；口径同 txRolesOfUserHeld）。
func (u *rbacUserRole) RolesOfUserHeld(ctx context.Context, userID uint) ([]uint, error) {
	return txRolesOfUserHeld(u.db.WithContext(ctx), userID)
}

// PermissionIDsOfUserHeld 用户经角色路径持有的权限点 id 集（非事务读；口径同
// txPermissionIDsOfUserHeld——service 预检用，事务内复判为准）。
func (u *rbacUserRole) PermissionIDsOfUserHeld(ctx context.Context, userID uint) ([]uint, error) {
	return txPermissionIDsOfUserHeld(u.db.WithContext(ctx), userID)
}

// RoleIDsOfUser 用户当前有效绑定的角色 id 集（非事务读；不看角色启停）。
func (u *rbacUserRole) RoleIDsOfUser(ctx context.Context, userID uint) ([]uint, error) {
	return txCurrentRoleIDs(u.db.WithContext(ctx), userID)
}
