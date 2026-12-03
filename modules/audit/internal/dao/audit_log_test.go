package dao_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/filter"
	"server-api/modules/audit/internal/model"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// 本用例族的数据隔离：UserID 取 9100xx 段（共享 MySQL 库的其他测试不会撞），
// 路由前缀 audit-t* 用后即清（含失败运行残留）。
const (
	auditTestUserID1 uint = 910001
	auditTestUserID2 uint = 910002
)

// TestSaveAndListAudits 批量写入 + Filter 过滤 + 分页（offset/limit/total）。
func TestSaveAndListAudits(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.AuditLog{}))
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route LIKE 'audit-t%'") }
	cleanup()
	t.Cleanup(cleanup)

	ctx := context.Background()
	base := time.Now()
	require.NoError(t, dao.NewAuditLog().Save(ctx, []model.AuditLog{
		{Port: "admin", UserID: auditTestUserID1, Account: "a@t.com", Role: "super",
			Method: "POST", Route: "audit-t-a", Status: 201, LatencyMs: 12, IP: "127.0.0.1",
			UA: "ua-test/1.0", TraceID: "trace-a", BodyDigest: `{"account":"a@t.com","password":"****"}`},
		{Port: "admin", UserID: auditTestUserID2, Account: "b@t.com", Role: "super",
			Method: "GET", Route: "audit-t-b", Status: 200, LatencyMs: 3, IP: "127.0.0.1",
			UA: "ua-test/1.0", TraceID: "trace-b", BodyDigest: "page=2"},
		{Port: "admin", UserID: auditTestUserID2, Account: "b@t.com", Role: "super",
			Method: "GET", Route: "audit-t-c", Status: 404, LatencyMs: 7, IP: "127.0.0.1",
			UA: "ua-test/2.0", TraceID: "trace-c", BodyDigest: ""},
	}))

	// UserID 过滤 + 分页：total=2、limit=1 首行为 DESC 序最新（audit-t-c）
	got, total, err := dao.NewAuditLog().List(ctx, filter.AuditLog{UserID: auditTestUserID2}, 0, 1)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	require.Len(t, got, 1)
	assert.Equal(t, "audit-t-c", got[0].Route)
	assert.Equal(t, "admin", got[0].Port)
	assert.Equal(t, auditTestUserID2, got[0].UserID)
	assert.Equal(t, "b@t.com", got[0].Account)
	assert.Equal(t, "super", got[0].Role)
	assert.Equal(t, "GET", got[0].Method)
	assert.Equal(t, 404, got[0].Status)
	assert.Equal(t, int64(7), got[0].LatencyMs)
	assert.Equal(t, "127.0.0.1", got[0].IP)
	assert.Equal(t, "ua-test/2.0", got[0].UA)
	assert.Equal(t, "trace-c", got[0].TraceID)
	assert.NotZero(t, got[0].ID)
	assert.False(t, got[0].CreatedAt.IsZero())

	// offset=1 → DESC 第 2 行
	got2, _, err := dao.NewAuditLog().List(ctx, filter.AuditLog{UserID: auditTestUserID2}, 1, 1)
	require.NoError(t, err)
	require.Len(t, got2, 1)
	assert.Equal(t, "audit-t-b", got2[0].Route)
	assert.Equal(t, "page=2", got2[0].BodyDigest)

	// Route 精确过滤
	_, totalRoute, err := dao.NewAuditLog().List(ctx, filter.AuditLog{Route: "audit-t-a"}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), totalRoute)

	// 时间范围过滤（含写入时刻 ±1min）
	start, end := base.Add(-time.Minute), base.Add(time.Minute)
	_, totalRange, err := dao.NewAuditLog().List(ctx,
		filter.AuditLog{UserID: auditTestUserID2, Start: &start, End: &end}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(2), totalRange)

	// Start 在未来 → 空
	future := base.Add(time.Hour)
	_, totalNone, err := dao.NewAuditLog().List(ctx,
		filter.AuditLog{UserID: auditTestUserID2, Start: &future}, 0, 10)
	require.NoError(t, err)
	assert.Zero(t, totalNone)
}

// TestUnreachableDBSemantics 连接不可达语义分工：Save 静默 nil（异步 writer
// 丢批路径依赖——运维证据由 writer.persist 的取连接预检日志承担）；List
// 返回错误（查询面把连接故障包装为 ecode.ErrorHandleFailed 上报，不以 200 空列表掩盖）。
func TestUnreachableDBSemantics(t *testing.T) {
	cfg := config.Current()
	if cfg.Modules == nil { // 测试配置无 [modules] 段：nil map 直写 panic
		cfg.Modules = map[string]config.ModuleConfig{}
	}
	old, had := cfg.Modules["audit"]
	cfg.Modules["audit"] = config.ModuleConfig{DBConnect: "audit-ghost-conn"}
	t.Cleanup(func() {
		if had {
			cfg.Modules["audit"] = old
		} else {
			delete(cfg.Modules, "audit")
		}
	})

	assert.NoError(t, dao.NewAuditLog().Save(context.Background(), []model.AuditLog{{Route: "x"}}))
	_, _, err := dao.NewAuditLog().List(context.Background(), filter.AuditLog{}, 0, 10)
	require.Error(t, err, "查询面连接不可达应报错（不静默空结果）")
}

// TestSaveEmpty 空批次直接成功（不产生 gorm 空切片错误）。
func TestSaveEmpty(t *testing.T) {
	assert.NoError(t, dao.NewAuditLog().Save(context.Background(), nil))
}

// TestAuditSoftDeleteNotListed 软删除行不再出现在列表。
func TestAuditSoftDeleteNotListed(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.AuditLog{}))
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route LIKE 'audit-t%'") }
	cleanup()
	t.Cleanup(cleanup)

	ctx := context.Background()
	require.NoError(t, dao.NewAuditLog().Save(ctx, []model.AuditLog{
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-del"},
		{Port: "admin", UserID: auditTestUserID1, Route: "audit-t-keep"},
	}))

	_, totalBefore, err := dao.NewAuditLog().List(ctx, filter.AuditLog{UserID: auditTestUserID1}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(2), totalBefore)

	// 软删除一行（直接置 deleted_at）
	require.NoError(t, db.Exec("UPDATE audit_logs SET deleted_at = ? WHERE route = 'audit-t-del'", time.Now()).Error)

	entries, totalAfter, err := dao.NewAuditLog().List(ctx, filter.AuditLog{UserID: auditTestUserID1}, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(1), totalAfter)
	require.Len(t, entries, 1)
	assert.Equal(t, "audit-t-keep", entries[0].Route)
}
