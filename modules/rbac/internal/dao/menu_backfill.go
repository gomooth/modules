package dao

import (
	"context"

	"github.com/gomooth/xerror"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/model"
)

// BackfillMissing 增量菜单补种（命令 rbac:backfill-menus 的写路径；契约见
// IMenu.BackfillMissing）：按 path 逐节点幂等补建基线后增的缺失行。与建线
// （CreateBaseline）的分工：建线只服务空表首启、以「含软删全表计数」为判据
// 整树一次性落库；存量库的菜单表永远非空，后增页面只能逐节点按 path 补——
// 存在（含软删）即跳过，绝不复活被删菜单、绝不覆盖管理员的改名/调序/隐藏。
func (u *menu) BackfillMissing(ctx context.Context, seeds []model.MenuSeed, resolvePermission func(method, path string) (uint, bool)) ([]string, error) {
	if u.db == nil {
		return nil, xerror.New("rbac dao.menu: database connection " + DBName() + " unavailable")
	}
	if len(seeds) == 0 {
		return nil, nil
	}
	if err := validateMenuSeeds(seeds); err != nil {
		return nil, err
	}
	entryIDs := resolveMenuEntries(seeds, resolvePermission)

	// 全量菜单（含软删）一次读出拆两集：present 作「已存在」判据（软删行也算
	// 占位——管理员删过的菜单不重复建）、active 作建行父挂靠与后续引用解析的
	// path 索引（只挂未删行）
	var rows []model.Menu
	if err := u.db.WithContext(ctx).Unscoped().Find(&rows).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	present := make(map[string]struct{}, len(rows))
	active := make(map[string]uint, len(rows))
	for _, r := range rows {
		if r.Path == "" {
			continue
		}
		present[r.Path] = struct{}{}
		if !r.DeletedAt.Valid {
			active[r.Path] = r.ID
		}
	}

	created := make([]string, 0)
	var walk func(parentID uint, nodes []model.MenuSeed) error
	walk = func(parentID uint, nodes []model.MenuSeed) error {
		for i := range nodes {
			n := &nodes[i]
			if n.Path == "" {
				continue // 按钮/空 path 节点无法按 path 幂等匹配，不补
			}
			if _, ok := present[n.Path]; ok {
				// 已存在（含软删）：跳过。子树继续下探——软删父下不补子
				//（不挂到已删父下），活跃父下的缺行子照常补
				if _, alive := active[n.Path]; alive {
					if err := walk(active[n.Path], n.Children); err != nil {
						return err
					}
				}
				continue
			}
			row := &model.Menu{
				ParentID: parentID,
				Title:    n.Title,
				Type:     n.Type,
				Path:     n.Path,
				Sort:     n.Sort,
				Hidden:   n.Hidden,
				State:    1,
			}
			// 入口权限点仅页面节点持有：目录/按钮即使写了与某页面相同的引用
			// 字面量也不得继承（与建线同口径——permission_id 非零即被计为入口）
			if n.Type == attr.MenuTypePage {
				row.PermissionID = entryIDs[n.Permission]
			}
			if err := u.Create(ctx, row); err != nil {
				return err
			}
			present[n.Path] = struct{}{}
			active[n.Path] = row.ID
			created = append(created, n.Path)
			if err := walk(row.ID, n.Children); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(0, seeds); err != nil {
		return nil, err
	}
	return created, nil
}
