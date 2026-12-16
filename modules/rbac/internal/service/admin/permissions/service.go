package permissions

import (
	"context"
	"errors"
	"strings"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/ecode"
	"server-api/modules/rbac/internal/filter"
	"server-api/modules/rbac/internal/model"
)

// Service 权限点查询能力包（sync 命令生成的权限点经此列表/详情/编辑——L1
// 不提供手工建点，sync 是唯一生成源）。
type Service struct{}

// Paginate 权限点分页列表。
func (s *Service) Paginate(ctx context.Context, in *PaginateRequest) ([]*PermissionEntity, uint, error) {
	if err := in.Validate(); err != nil {
		return nil, 0, err
	}

	f := filter.Permission{
		Method:   in.FilterMethod,
		PathLike: in.FilterPathLike,
		State:    in.FilterState,
	}
	if in.FilterType != nil {
		t, err := attr.ParsePermissionType(*in.FilterType)
		if err != nil {
			return nil, 0, xerror.NewXCode(ecode.PermissionTypeInvalid)
		}
		f.Type = &t
	}

	records, total, err := dao.NewPermission().Paginate(ctx, dbquery.NewQuery(
		f,
		dbquery.WithSorts[filter.Permission](in.Sort),
		dbquery.WithOffsetPage[filter.Permission](in.Start, in.Limit),
	))
	if err != nil {
		return nil, 0, err
	}

	out := make([]*PermissionEntity, 0, len(records))
	for _, r := range records {
		out = append(out, toEntity(r))
	}
	return out, total, nil
}

// First 权限点详情。
func (s *Service) First(ctx context.Context, id uint) (*PermissionEntity, error) {
	record, err := dao.NewPermission().First(ctx, id)
	if err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// Sync 路由权限点同步（解析器取包级登记值；同步互斥被另一实例持有时报
// 101016）。
func (s *Service) Sync(ctx context.Context) (*SyncResult, error) {
	stats, err := core.SyncPermissions(ctx, core.MountAdminRoutes)
	if err != nil {
		if errors.Is(err, core.ErrSyncOccupied) {
			return nil, xerror.NewXCode(ecode.SyncOccupied)
		}
		return nil, err
	}
	result := &SyncResult{
		Created:       stats.Created,
		Updated:       stats.Updated,
		Exists:        stats.Exists,
		Merged:        stats.Merged,
		MovedBindings: stats.MovedBindings,
	}
	// 事件只在同步成功后发出（全局动作：before 为 null、after 为本次统计、
	// 对象 id 固定 "0"，见 syncObjectID）
	emitAudit(ctx, objTypePermission, syncObjectID, actionPermissionSync, nil, result)
	return result, nil
}

// Modify 修改权限点：名称与启停（全量替换）+ 归属菜单（menuId 三态：省略/null
// 不改；0 钉为未归属；>0 归属，菜单须存在）。名称去首尾空白后落库。页面入口
// 权限点的归属随页面不可改——携带 menuId 一律拒绝且入口锁定判定先于菜单
// 存在性、先于一切写（拒绝零写）；写后失效权限集缓存。
func (s *Service) Modify(ctx context.Context, id uint, in *ModifyPermissionRequest) (*PermissionEntity, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}

	// 目标读出即固化修改前快照（供领域审计；Update 指定列不回填结构体）
	record, err := dao.NewPermission().First(ctx, id)
	if err != nil {
		return nil, err
	}
	before := toEntity(record)

	if in.MenuID != nil {
		menuDAO := dao.NewMenu()
		entryCnt, err := menuDAO.CountByPermissionID(ctx, id)
		if err != nil {
			return nil, err
		}
		if entryCnt > 0 {
			return nil, xerror.NewXCode(ecode.PermissionMenuLocked)
		}
		if *in.MenuID > 0 {
			if _, err := menuDAO.First(ctx, *in.MenuID); err != nil {
				if xerror.IsErrorCode(err, xcode.DBRecordNotFound.Code()) {
					return nil, xerror.NewXCode(ecode.MenusNotFound)
				}
				return nil, err
			}
		}
	}

	// 名称/启停与归属菜单单事务写入（任一写失败整体回滚——停用落库后归属写
	// 失败不得半途返回：缓存失效被跳过时停用权限点按缓存继续授权至 TTL 到期）；
	// 名称以去首尾空白后的值落库
	if err := dao.NewPermission().Modify(ctx, id, strings.TrimSpace(in.Title), in.State, in.MenuID); err != nil {
		return nil, err
	}
	if err := core.InvalidatePermSet(ctx); err != nil {
		return nil, err
	}

	// 回读权威行（快照取库上实况）
	fresh, err := dao.NewPermission().First(ctx, id)
	if err != nil {
		return nil, err
	}
	entity := toEntity(fresh)
	emitAudit(ctx, objTypePermission, permissionObjectID(id), actionPermissionModify, before, entity)
	return entity, nil
}

// toEntity model → PermissionEntity。
func toEntity(p *model.Permission) *PermissionEntity {
	return &PermissionEntity{
		ID:          p.ID,
		CreatedTime: p.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedTime: p.UpdatedAt.Format("2006-01-02 15:04:05"),
		Type:        uint8(p.Type),
		Title:       p.Title,
		Method:      p.Method,
		Path:        p.Path,
		State:       p.State,
		MenuID:      p.MenuID,
	}
}
