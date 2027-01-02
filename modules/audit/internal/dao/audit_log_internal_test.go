package dao

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/modules/audit/internal/filter"
	"server-api/modules/audit/internal/model"
)

// TestAuditLogListZeroValueDAO 零值 DAO 守卫语义：直构零值结构体（db/searcher
// 均 nil）钉死两条守卫——查询方法报连接不可达错误（查询面不以空结果掩盖连接
// 故障）、Save 静默 nil（异步 writer 丢批路径不 panic 不反压）。工厂在连接
// 不可达时返回的即此零值形态，工厂路径由 TestUnreachableDBSemantics 覆盖。
func TestAuditLogListZeroValueDAO(t *testing.T) {
	a := &auditLog{}
	ctx := context.Background()

	_, _, err := a.List(ctx, filter.AuditLog{}, 0, 10)
	require.Error(t, err, "零值 DAO 查询应报连接不可达错误")
	assert.Contains(t, err.Error(), "unavailable", "错误应点名连接不可达")

	assert.NoError(t, a.Save(ctx, []model.AuditLog{{Route: "x"}}), "零值 DAO 的 Save 应静默 nil（丢批路径）")
}
