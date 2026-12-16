package permissions

import (
	"context"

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

// Service 权限点查询能力包（sync 命令生成的权限点经此列表/详情——L1
// 不提供手工建点，sync 是唯一生成源）。
type Service struct{}

// Paginate 权限点分页列表。
func (s *Service) Paginate(ctx context.Context, in *PaginateRequest) ([]*entity, uint, error) {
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

	out := make([]*entity, 0, len(records))
	for _, r := range records {
		out = append(out, toEntity(r))
	}
	return out, total, nil
}

// First 权限点详情。
func (s *Service) First(ctx context.Context, id uint) (*entity, error) {
	record, err := dao.NewPermission().First(ctx, id)
	if err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// Modify 修改权限点归属菜单（menuId 三态：省略/null 不改；0 钉为未归属；
// >0 归属，菜单须存在）。页面入口权限点的归属随页面不可改——携带 menuId
// 一律拒绝且入口锁定判定先于菜单存在性；写后失效权限集缓存。
func (s *Service) Modify(ctx context.Context, id uint, in *ModifyPermissionRequest) (*entity, error) {
	menuDAO := dao.NewMenu()
	if in.MenuID != nil {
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
		if err := dao.NewPermission().SetMenuID(ctx, id, *in.MenuID); err != nil {
			return nil, err
		}
		if err := core.InvalidatePermSet(ctx); err != nil {
			return nil, err
		}
	}
	record, err := dao.NewPermission().First(ctx, id)
	if err != nil {
		return nil, err
	}
	return toEntity(record), nil
}

// toEntity model → entity。
func toEntity(p *model.Permission) *entity {
	return &entity{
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
