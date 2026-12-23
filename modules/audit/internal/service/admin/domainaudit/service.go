// Package domainaudit 领域审计检索服务（管理端 admin 面 domainaudit 域的能力包）：
// 分页检索、筛选项词表与流式导出（游标分批 + date-only 时间区间语义，解析与
// 边界口径下沉 shared/timerange）。
package domainaudit

import (
	"context"

	"github.com/gomooth/xerror"

	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/filter"
	"server-api/modules/audit/internal/model"
	"server-api/shared/ecode"
	"server-api/shared/timerange"
)

// 分页缺省与上限：page_size 越界收敛；page 缺省（form 绑定零值 0）按 1、
// 负值与越界报 10001（深翻页防护，界限内 offset 乘法自然安全）。缺省语义与
// 操作审计检索（admin/audit）一致——两个列表端点同一页参数口径。
const (
	domainAuditListDefaultPageSize = 20
	domainAuditListMaxPageSize     = 100
	domainAuditListMaxPage         = 10000
)

// Service 领域审计检索服务（薄封装 dao；连接名经 dao.DBName()）。
type Service struct{}

// List 分页查询领域审计日志（最新在前）。
func (s *Service) List(ctx context.Context, in *ListRequest) (*ListResponse, error) {
	f, err := buildFilter(conditionsOfList(in))
	if err != nil {
		return nil, err
	}

	page, pageSize := in.Page, in.PageSize
	if page == 0 {
		page = 1
	}
	if page < 0 || page > domainAuditListMaxPage {
		return nil, xerror.NewXCode(ecode.ErrorBadRequest)
	}
	if pageSize < 1 {
		pageSize = domainAuditListDefaultPageSize
	}
	if pageSize > domainAuditListMaxPageSize {
		pageSize = domainAuditListMaxPageSize
	}

	rows, total, err := dao.NewDomainAuditLog().List(ctx, f, (page-1)*pageSize, pageSize)
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorHandleFailed)
	}

	res := &ListResponse{Total: total, Items: make([]Item, 0, len(rows))}
	for _, r := range rows {
		res.Items = append(res.Items, toItem(r))
	}
	return res, nil
}

// Facets 筛选项词表（对象类型与动作类型的取值集合，DAO 去重升序、空表空切片）。
func (s *Service) Facets(ctx context.Context) (*FacetsResponse, error) {
	objectTypes, actionTypes, err := dao.NewDomainAuditLog().Facets(ctx)
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorHandleFailed)
	}
	return &FacetsResponse{ObjectTypes: objectTypes, ActionTypes: actionTypes}, nil
}

// conditions List/Export 共用的筛选条件段（两请求结构体的同名字段聚合——过滤
// 构建与时间区间校验只写一份）。
type conditions struct {
	objectType  string
	objectID    string
	actionType  string
	actorID     uint
	accountLike string
	start       string
	end         string
}

func conditionsOfList(in *ListRequest) conditions {
	return conditions{
		objectType:  in.ObjectType,
		objectID:    in.ObjectID,
		actionType:  in.ActionType,
		actorID:     in.ActorID,
		accountLike: in.Account,
		start:       in.Start,
		end:         in.End,
	}
}

func conditionsOfExport(in *ExportRequest) conditions {
	return conditions{
		objectType:  in.ObjectType,
		objectID:    in.ObjectID,
		actionType:  in.ActionType,
		actorID:     in.ActorID,
		accountLike: in.Account,
		start:       in.Start,
		end:         in.End,
	}
}

// buildFilter 查询过滤构建：精确条件直传（零值不筛选），时间参数解析
// （date-only end 的含当日语义）与 start/end 次序校验在此收口。
func buildFilter(c conditions) (filter.DomainAuditLog, error) {
	f := filter.DomainAuditLog{
		ObjectType: c.objectType,
		ObjectID:   c.objectID,
		ActionType: c.actionType,
		ActorID:    c.actorID,
		// 账号模糊不做转义直传：DAO 的 List 对 LIKE 关键字已按字面转义
		AccountLike: c.accountLike,
	}
	if c.start != "" {
		t, err := timerange.ParseStart(c.start)
		if err != nil {
			return filter.DomainAuditLog{}, err
		}
		f.Start = &t
	}
	if c.end != "" {
		t, exclusive, err := timerange.ParseEnd(c.end)
		if err != nil {
			return filter.DomainAuditLog{}, err
		}
		f.End = &t
		f.EndExclusive = exclusive
	}
	if err := timerange.CheckOrder(f.Start, f.End, f.EndExclusive); err != nil {
		return filter.DomainAuditLog{}, err
	}
	return f, nil
}

// toItem 行映射（显式字段来源；循环内纯内存组装，零 DAO 调用）。
func toItem(r model.DomainAuditLog) Item {
	return Item{
		ID:         r.ID,
		ActorID:    r.ActorID,
		Account:    r.Account,
		IP:         r.IP,
		RequestID:  r.RequestID,
		ActionType: r.ActionType,
		ObjectType: r.ObjectType,
		ObjectID:   r.ObjectID,
		Before:     r.Before,
		After:      r.After,
		CreatedAt:  r.CreatedAt,
	}
}
