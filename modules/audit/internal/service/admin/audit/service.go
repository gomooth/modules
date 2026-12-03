// Package audit 审计查询服务（管理端 admin 面 audit 域的能力包）：分页查询
// 审计日志（深翻页防护 + date-only 时间区间语义）。
package audit

import (
	"context"
	"time"

	"github.com/gomooth/xerror"

	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/filter"
	"server-api/shared/ecode"
)

// 分页缺省与上限：page_size 越界收敛；page 必填 1-based，缺省（form
// 绑定零值 0）与越界一律报 10001（深翻页防护——offset=(page-1)×page_size，
// 界限内 10000×100<2^31 乘法自然安全，越界形态含溢出字面量均被界限拦截）。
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
		t, err := parseAuditTime(in.Start, false)
		if err != nil {
			return nil, xerror.NewXCode(ecode.ErrorBadRequest)
		}
		f.Start = &t
	}
	if in.End != "" {
		t, err := parseAuditTime(in.End, true)
		if err != nil {
			return nil, xerror.NewXCode(ecode.ErrorBadRequest)
		}
		f.End = &t
	}

	page, pageSize := in.Page, in.PageSize
	if page < 1 || page > auditListMaxPage {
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

var auditTimeLayouts = []string{"2006-01-02 15:04:05", "2006-01-02", time.RFC3339}

// parseAuditTime 解析时间参数（本地时区）；upperBound（end）的 date-only 取当日末。
func parseAuditTime(s string, upperBound bool) (time.Time, error) {
	for _, layout := range auditTimeLayouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			if layout == "2006-01-02" && upperBound {
				return t.Add(24*time.Hour - time.Second), nil
			}
			return t, nil
		}
	}
	return time.Time{}, xerror.New("invalid time param")
}
