// Package audit 审计查询服务（管理端 admin 面 audit 域的能力包）：分页查询
// 审计日志（深翻页防护 + date-only 时间区间语义，解析与边界口径下沉
// shared/timerange）。
package audit

import (
	"context"

	"github.com/gomooth/xerror"

	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/filter"
	"server-api/shared/ecode"
	"server-api/shared/timerange"
)

// 分页缺省与上限：page_size 越界收敛；page 缺省（form 绑定零值 0）按 1、
// 负值与越界报 10001（深翻页防护——offset=(page-1)×page_size，界限内
// 10000×100<2^31 乘法自然安全，越界形态含溢出字面量均被界限拦截）。
const (
	auditListDefaultPageSize = 20
	auditListMaxPageSize     = 100
	auditListMaxPage         = 10000
)

// Service 审计查询服务（薄封装 dao.List；连接名经 dao.DBName()）。
type Service struct{}

// List 分页查询审计日志（最新在前）。
func (s *Service) List(ctx context.Context, in *ListRequest) (*ListResponse, error) {
	f := filter.AuditLog{UserID: in.UserID, Route: in.Route}
	if in.Start != "" {
		t, err := timerange.ParseStart(in.Start)
		if err != nil {
			return nil, err // timerange 错误已带 10001，直接透传
		}
		f.Start = &t
	}
	if in.End != "" {
		t, exclusive, err := timerange.ParseEnd(in.End)
		if err != nil {
			return nil, err
		}
		f.End = &t
		f.EndExclusive = exclusive
	}
	if err := timerange.CheckOrder(f.Start, f.End, f.EndExclusive); err != nil {
		return nil, err
	}

	page, pageSize := in.Page, in.PageSize
	if page == 0 {
		page = 1
	}
	if page < 0 || page > auditListMaxPage {
		return nil, xerror.NewXCode(ecode.ErrorBadRequest)
	}
	if pageSize < 1 {
		pageSize = auditListDefaultPageSize
	}
	if pageSize > auditListMaxPageSize {
		pageSize = auditListMaxPageSize
	}

	entries, total, err := dao.NewAuditLog().List(ctx, f, (page-1)*pageSize, pageSize)
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorHandleFailed)
	}

	res := &ListResponse{Total: total, Items: make([]Item, 0, len(entries))}
	for _, e := range entries {
		res.Items = append(res.Items, Item{
			ID:         e.ID,
			Port:       e.Port,
			UserID:     e.UserID,
			Account:    e.Account,
			Role:       e.Role,
			Method:     e.Method,
			Route:      e.Route,
			Status:     e.Status,
			LatencyMs:  e.LatencyMs,
			IP:         e.IP,
			UA:         e.UA,
			TraceID:    e.TraceID,
			BodyDigest: e.BodyDigest,
			CreatedAt:  e.CreatedAt,
		})
	}
	return res, nil
}
