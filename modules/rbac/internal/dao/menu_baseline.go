package dao

import (
	"context"
	"strings"

	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"gorm.io/gorm"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/model"
)

// CreateBaseline 菜单树基线一次性建线（种子用）：菜单表「含软删行」非空即视同
// 已初始化，返回 false 不写——管理员对默认菜单的改名/调序/删除绝不复活或重复
// 创建；为空则单事务按种子递归建行（父先于子，回填 parent_id），返回 true。
// 种子先经校验（见 validateMenuSeeds，与预置角色种子同口径）——非法种子报
// 请求参数错误、不触达解析回调与库。建线行恒启用（State=1）；页面节点的入口
// 权限点经回调解析为 permission_id（目录与按钮节点恒 0；解析不到置 0 不阻断
// 建线）。回调在事务外预先解析（回调可能查库——事务内不得再从连接池取连接），
// 事务内只做纯写入；任一节点写入失败整树回滚。「计数+建线」临界区的跨进程
// 互斥由调用方持种子锁保证（空表计数无法行锁）。
func (u *menu) CreateBaseline(ctx context.Context, seeds []model.MenuSeed, resolvePermission func(method, path string) (uint, bool)) (bool, error) {
	if u.db == nil {
		return false, xerror.New("rbac dao.menu: database connection " + DBName() + " unavailable")
	}
	if len(seeds) == 0 {
		return false, nil
	}
	if err := validateMenuSeeds(seeds); err != nil {
		return false, err
	}
	entryIDs := resolveMenuEntries(seeds, resolvePermission)

	created := false
	err := u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cnt int64
		if err := tx.Unscoped().Model(&model.Menu{}).Count(&cnt).Error; err != nil {
			return err
		}
		if cnt > 0 {
			return nil
		}
		created = true
		return insertMenuSeeds(tx, 0, seeds, entryIDs)
	})
	if err != nil {
		return false, wrapDBErr(err)
	}
	return created, nil
}

// validateMenuSeeds 菜单种子校验（递归全树，写库前；与预置角色种子的校验同
// 口径）：空标题、菜单类型不在值域 → 请求参数错误；任一节点不合法整份种子
// 拒建（建出半棵缺标题/类型非法的树比不建更糟）。
func validateMenuSeeds(seeds []model.MenuSeed) error {
	for _, s := range seeds {
		if len(s.Title) == 0 {
			return xerror.NewXCode(xcode.DBRequestParamError)
		}
		if _, err := attr.ParseMenuType(uint8(s.Type)); err != nil {
			return xerror.NewXCode(xcode.DBRequestParamError)
		}
		if err := validateMenuSeeds(s.Children); err != nil {
			return err
		}
	}
	return nil
}

// resolveMenuEntries 页面节点的入口引用 → 权限点 id（键为引用字面量；回调 nil
// 不解析，全部落 0）。"METHOD /path" 以首个空格切分；无空格的畸形引用不解析。
func resolveMenuEntries(seeds []model.MenuSeed, resolvePermission func(method, path string) (uint, bool)) map[string]uint {
	entries := make(map[string]uint)
	if resolvePermission == nil {
		return entries
	}
	var walk func(nodes []model.MenuSeed)
	walk = func(nodes []model.MenuSeed) {
		for _, n := range nodes {
			if n.Type == attr.MenuTypePage && len(n.Permission) > 0 {
				if method, path, ok := strings.Cut(n.Permission, " "); ok {
					entries[n.Permission], _ = resolvePermission(method, path)
				}
			}
			walk(n.Children)
		}
	}
	walk(seeds)
	return entries
}

// insertMenuSeeds 事务内递归建行（调用方已在事务内）：父行先建取 id，子行引用。
func insertMenuSeeds(tx *gorm.DB, parentID uint, seeds []model.MenuSeed, entryIDs map[string]uint) error {
	for _, s := range seeds {
		row := &model.Menu{
			ParentID: parentID,
			Title:    s.Title,
			Type:     s.Type,
			Path:     s.Path,
			Sort:     s.Sort,
			Hidden:   s.Hidden,
			State:    1,
		}
		// 入口权限点仅页面节点持有：目录/按钮即使写了与某页面相同的引用字面量
		// 也不得继承——permission_id 非零即被计为入口（牵动归属锁定）
		if s.Type == attr.MenuTypePage {
			row.PermissionID = entryIDs[s.Permission]
		}
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		if err := insertMenuSeeds(tx, row.ID, s.Children, entryIDs); err != nil {
			return err
		}
	}
	return nil
}
