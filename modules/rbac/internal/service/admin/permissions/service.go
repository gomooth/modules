package permissions

import (
	"context"

	"github.com/gomooth/framework/dbquery"
	"github.com/zywaited/xcopy"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/filter"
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
			return nil, 0, err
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
		e := new(entity)
		_ = xcopy.Copy(e, r)
		out = append(out, e)
	}
	return out, total, nil
}

// First 权限点详情。
func (s *Service) First(ctx context.Context, id uint) (*entity, error) {
	record, err := dao.NewPermission().First(ctx, id)
	if err != nil {
		return nil, err
	}
	e := new(entity)
	_ = xcopy.Copy(e, record)
	return e, nil
}
