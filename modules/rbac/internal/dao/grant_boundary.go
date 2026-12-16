package dao

import (
	"context"

	"github.com/gomooth/xerror"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/model"
)

// 授权边界读的名目（故障注入缝的 read 标识）。
const (
	readSuperRole     = "super_role"     // 保留角色定位
	readIsSuper       = "is_super"       // 用户 super 判定
	readRolesHeld     = "roles_held"     // 持有角色集
	readCurrentRoles  = "current_roles"  // 现状绑定集
	readPermissionIDs = "permission_ids" // 持有的权限点集（角色路径 ∪ 直授）
)

// txFaultHook 事务路径边界读的故障注入缝，仅测试设置：事务内每次边界读执行前
// 先咨询它（read=读名目，userID=读的主体），返回非 nil 即视为该读失败——用于
// 验证读失败的落向。非事务预检路径不触发（预检不改状态，注入语义只对事务内
// 判定有意义）。生产代码不得设置。
var txFaultHook func(tx *gorm.DB, read string, userID uint) error

// injectFault 边界读前置的注入检查。
func injectFault(tx *gorm.DB, read string, userID uint) error {
	if txFaultHook == nil {
		return nil
	}
	return txFaultHook(tx, read, userID)
}

// boundaryReader 授权边界读句柄——非事务预检与事务内守卫共用同一套读，仅两处
// 不同：
//   - lock=true（事务路径）：保留角色行、目标角色行与现状绑定集取 FOR UPDATE
//     行锁（当前读：读最新已提交值、并发写在锁定行上串行化），故障注入缝生效；
//   - lock=false（非事务预检）：不加锁、注入缝不触发。
//
// 读失败后的落向（只收紧不放开）由调用方——各替换判定函数——统一给出，两路径
// 一致。
type boundaryReader struct {
	db   *gorm.DB
	lock bool
}

// locking 行级写锁子句包装：仅事务路径且方言支持（mysql/postgres）时追加
// FOR UPDATE；预检路径与其余驱动（sqlite 等，写事务本身串行化）为恒等包装。
// 返回的包装作用于查询链末（finisher 之前）。
func (r boundaryReader) locking() func(*gorm.DB) *gorm.DB {
	if !r.lock {
		return func(q *gorm.DB) *gorm.DB { return q }
	}
	return rowLocking(r.db)
}

// inject 边界读前置的注入检查（仅事务路径触发）。
func (r boundaryReader) inject(read string, userID uint) error {
	if !r.lock {
		return nil
	}
	return injectFault(r.db, read, userID)
}

// superRoleID 按标题定位保留角色 id；不存在返回 0。单行语义以 Limit(1) 钉住
// （标题唯一索引下至多一行，不多取）。启用态不在此判定——是否「有效 super」由
// isSuper 按「启用角色 + 有效绑定」口径判定。
func (r boundaryReader) superRoleID(superTitle string) (uint, error) {
	if superTitle == "" {
		return 0, nil
	}
	if err := r.inject(readSuperRole, 0); err != nil {
		return 0, err
	}
	var ids []uint
	if err := r.db.Model(&model.Role{}).Where("title = ?", superTitle).Limit(1).Pluck("id", &ids).Error; err != nil {
		return 0, wrapDBErr(err)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	return ids[0], nil
}

// isSuper 用户是否为有效 super 持有人：保留角色启用 + 有效绑定。
// superRoleID <= 0 恒否（保留角色不存在即无人是 super）。
func (r boundaryReader) isSuper(userID, superRoleID uint) (bool, error) {
	if superRoleID <= 0 {
		return false, nil
	}
	if err := r.inject(readIsSuper, userID); err != nil {
		return false, err
	}
	var cnt int64
	if err := r.db.Model(&model.RbacUserRole{}).
		Joins("JOIN roles r ON r.id = rbac_user_roles.role_id AND r.state = 1 AND r.deleted_at IS NULL").
		Where("rbac_user_roles.user_id = ? AND rbac_user_roles.role_id = ? AND rbac_user_roles.deleted_at IS NULL",
			userID, superRoleID).
		Count(&cnt).Error; err != nil {
		return false, wrapDBErr(err)
	}
	return cnt > 0, nil
}

// rolesOfUserHeld 用户持有的启用角色 id 集（有效绑定 + 启用角色；软删绑定、
// 停用与软删角色均不计入，升序）——非 super 操作者的授予范围上界。
func (r boundaryReader) rolesOfUserHeld(userID uint) ([]uint, error) {
	if err := r.inject(readRolesHeld, userID); err != nil {
		return nil, err
	}
	var ids []uint
	if err := r.db.Model(&model.Role{}).
		Joins("JOIN rbac_user_roles rur ON rur.role_id = roles.id AND rur.deleted_at IS NULL").
		Where("rur.user_id = ? AND roles.state = 1 AND roles.deleted_at IS NULL", userID).
		Order("roles.id ASC").
		Pluck("roles.id", &ids).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}

// userHoldsPermissionSQL 用户持有权限点的判定条件（角色路径 ∪ 直授）：有效角色
// 绑定 + 启用角色 + 有效关联，或有效直授。授权集查询（PermissionsOfUser）与
// 持有集查询（permissionIDsOfUserHeld）共用同一份路径定义；不含权限点启停与
// 软删谓词——启用口径由授权集查询另加、持有口径不看启停（两口径有意分立），
// 权限点软删经 gorm 作用域自动附加。两个占位符均为 user id。
const userHoldsPermissionSQL = "EXISTS (SELECT 1 FROM role_permissions rp " +
	"JOIN rbac_user_roles rur ON rur.role_id = rp.role_id AND rur.deleted_at IS NULL " +
	"JOIN roles r ON r.id = rp.role_id AND r.state = 1 AND r.deleted_at IS NULL " +
	"WHERE rp.permission_id = permissions.id AND rp.deleted_at IS NULL AND rur.user_id = ?) " +
	"OR EXISTS (SELECT 1 FROM rbac_user_permissions rup " +
	"WHERE rup.permission_id = permissions.id AND rup.deleted_at IS NULL AND rup.user_id = ?)"

// whereUserHoldsPermission 给权限点查询追加「用户持有」条件（整体括号归组，
// 与其余条件的 AND 组合不因 OR 改变优先级）。
func whereUserHoldsPermission(db *gorm.DB, userID uint) *gorm.DB {
	return db.Where("("+userHoldsPermissionSQL+")", userID, userID)
}

// permissionIDsOfUserHeld 用户持有的权限点 id 集（角色路径 ∪ 直授：有效绑定 +
// 启用角色 + 有效关联，或有效直授；不看权限点启停）。
func (r boundaryReader) permissionIDsOfUserHeld(userID uint) ([]uint, error) {
	if err := r.inject(readPermissionIDs, userID); err != nil {
		return nil, err
	}
	var ids []uint
	if err := whereUserHoldsPermission(r.db.Model(&model.Permission{}).Distinct(), userID).
		Pluck("permissions.id", &ids).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}

// currentRoleIDs 用户当前有效绑定的角色 id 集（不看角色启停——授权范围按
// 「现状集 → 请求集」的新增判定，已绑定的角色不构成新增）。
func (r boundaryReader) currentRoleIDs(userID uint) ([]uint, error) {
	if err := r.inject(readCurrentRoles, userID); err != nil {
		return nil, err
	}
	var ids []uint
	if err := r.db.Model(&model.RbacUserRole{}).
		Where("user_id = ?", userID).
		Order("role_id ASC").
		Pluck("role_id", &ids).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	return ids, nil
}

// 以下裸读（不加锁、注入缝不触发）供导出读方法与用例直调，口径与
// boundaryReader 同名读一致；授权边界的预检与事务内判定走各替换判定函数，
// 不经这些裸读。

// txSuperRoleID 按标题定位保留角色 id（裸读；不存在返回 0）。
func txSuperRoleID(tx *gorm.DB, superTitle string) (uint, error) {
	return boundaryReader{db: tx}.superRoleID(superTitle)
}

// txIsSuper 用户是否为有效 super 持有人（裸读）。
func txIsSuper(tx *gorm.DB, userID, superRoleID uint) (bool, error) {
	return boundaryReader{db: tx}.isSuper(userID, superRoleID)
}

// txRolesOfUserHeld 用户持有的启用角色 id 集（裸读）。
func txRolesOfUserHeld(tx *gorm.DB, userID uint) ([]uint, error) {
	return boundaryReader{db: tx}.rolesOfUserHeld(userID)
}

// txPermissionIDsOfUserHeld 用户持有的权限点 id 集（角色路径 ∪ 直授；裸读）。
func txPermissionIDsOfUserHeld(tx *gorm.DB, userID uint) ([]uint, error) {
	return boundaryReader{db: tx}.permissionIDsOfUserHeld(userID)
}

// txCurrentRoleIDs 用户当前有效绑定的角色 id 集（裸读）。
func txCurrentRoleIDs(tx *gorm.DB, userID uint) ([]uint, error) {
	return boundaryReader{db: tx}.currentRoleIDs(userID)
}

// AddedIDs 请求集 − 现状集（去重，按请求顺序保序）——本次真正新增的 id。
// 授予范围判定只约束新增（收回不受限）。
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

// ensureRolesExist 角色存在性校验（软删视同不存在；请求重复 id 不误报不存在）。
func ensureRolesExist(db *gorm.DB, roleIDs []uint) error {
	dedup := uniqueIDs(roleIDs)
	if len(dedup) == 0 {
		return nil
	}
	var cnt int64
	if err := db.Model(&model.Role{}).Where("id IN ?", dedup).Count(&cnt).Error; err != nil {
		return wrapDBErr(err)
	}
	if cnt != int64(len(dedup)) {
		return xerror.NewXCode(ecode.RolesNotFound)
	}
	return nil
}

// ensurePermissionsExist 权限点存在性校验（软删视同不存在；不看启停——启停属
// 授权口径，不属存在性；请求重复 id 不误报不存在）。
func ensurePermissionsExist(db *gorm.DB, permissionIDs []uint) error {
	dedup := uniqueIDs(permissionIDs)
	if len(dedup) == 0 {
		return nil
	}
	var cnt int64
	if err := db.Model(&model.Permission{}).Where("id IN ?", dedup).Count(&cnt).Error; err != nil {
		return wrapDBErr(err)
	}
	if cnt != int64(len(dedup)) {
		return xerror.NewXCode(ecode.PermissionsNotFound)
	}
	return nil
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

// IsSuper 用户是否为有效 super 持有人（启用保留角色 + 有效绑定；非事务裸读，
// 不加锁）。保留角色不存在返 false。授权边界的预检与事务内判定统一经 dao 内
// 的替换判定函数，不经本方法。
func (u *rbacUserRole) IsSuper(ctx context.Context, userID uint, superTitle string) (bool, error) {
	r := boundaryReader{db: u.db.WithContext(ctx)}
	superID, err := r.superRoleID(superTitle)
	if err != nil {
		return false, err
	}
	return r.isSuper(userID, superID)
}

// RolesOfUserHeld 用户持有的启用角色 id 集（非事务裸读；口径同判定内持有集读）。
func (u *rbacUserRole) RolesOfUserHeld(ctx context.Context, userID uint) ([]uint, error) {
	return txRolesOfUserHeld(u.db.WithContext(ctx), userID)
}

// PermissionIDsOfUserHeld 用户持有的权限点 id 集（角色路径 ∪ 直授；非事务裸读，
// 口径同判定内持有集读）。
func (u *rbacUserRole) PermissionIDsOfUserHeld(ctx context.Context, userID uint) ([]uint, error) {
	return txPermissionIDsOfUserHeld(u.db.WithContext(ctx), userID)
}

// RoleIDsOfUser 用户当前有效绑定的角色 id 集（非事务裸读；不看角色启停）。
func (u *rbacUserRole) RoleIDsOfUser(ctx context.Context, userID uint) ([]uint, error) {
	return txCurrentRoleIDs(u.db.WithContext(ctx), userID)
}
