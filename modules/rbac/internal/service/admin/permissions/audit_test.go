package permissions

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/mq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
	sharedaudit "server-api/shared/audit"
	sharedevents "server-api/shared/events"
)

// —— 权限点写路径领域审计（编辑与同步经平台契约发出事件）——

// 测试装置与 account 管理端 user 服务包同形（记录式假生产者 + 审计门控开关）；
// 记录式生产者保留全部消息——本用例族一次流程连发多条事件，按序断言各写路径
// 的载荷。
//
// capturedMessage 记录式生产者捕获的一条消息：目标 topic 与载荷原文。
type capturedMessage struct {
	dest    string
	payload []byte
}

// captureProducer 记录式假生产者（mqhelper 测试注册形态：RegisterProducer 登记
// 工厂、用例结束 UnregisterProducerForTest 反注册并复位懒构造单例）——Emit
// 同步调用 Produce，无并发，切片免锁。
type captureProducer struct {
	messages []capturedMessage
}

func (p *captureProducer) Start(context.Context) error    { return nil }
func (p *captureProducer) Shutdown(context.Context) error { return nil }

func (p *captureProducer) Produce(_ context.Context, dest string, message []byte, _ ...mq.ProduceOption) error {
	p.messages = append(p.messages, capturedMessage{dest: dest, payload: message})
	return nil
}

func (p *captureProducer) ProduceBatch(context.Context, string, [][]byte, ...mq.ProduceOption) error {
	return nil
}

// registerCaptureProducer 登记录录式假生产者并把 [producer].engine 指向它
// （用例结束还原配置、反注册、复位单例）。
func registerCaptureProducer(t *testing.T) *captureProducer {
	t.Helper()

	const engine = "test-rbac-permissions-audit"
	p := &captureProducer{}
	mqhelper.RegisterProducer(engine, func() (mq.IProducer, error) { return p, nil })
	t.Cleanup(func() { mqhelper.UnregisterProducerForTest(engine) })

	saved := global.Config().Producer.Engine
	global.Config().Producer.Engine = engine
	t.Cleanup(func() { global.Config().Producer.Engine = saved })
	return p
}

// setAuditEmitEnabled 切换审计启动态门控（发出与落库消费者同一门控），用例
// 结束还原。
func setAuditEmitEnabled(t *testing.T, enabled bool) {
	t.Helper()
	cfg := global.Config()
	old := cfg.Server.Admin.Audit.Enabled
	t.Cleanup(func() { cfg.Server.Admin.Audit.Enabled = old })
	cfg.Server.Admin.Audit.Enabled = enabled
}

// decodeAuditEvent 把捕获的载荷解码为领域审计事件（非法 JSON 即致命）。
func decodeAuditEvent(t *testing.T, raw []byte) sharedaudit.Event {
	t.Helper()
	var ev sharedaudit.Event
	require.NoError(t, json.Unmarshal(raw, &ev), "载荷应为合法 JSON")
	return ev
}

// setupPermAudit 审计用例的表结构与种子清理（internal 包不跑模块迁移——表按
// model 自建；同步入口会扫权限点全表做存量收敛，绑定两表一并自建；清理仅限
// 本用例前缀，防跨用例互踩）。
func setupPermAudit(t *testing.T) {
	t.Helper()
	db, _ := global.Database().Get(dao.DBName())
	require.NoError(t, db.AutoMigrate(&model.Permission{}, &model.RolePermission{},
		&model.RbacUserPermission{}, &model.Menu{}))
	cleanup := func() {
		db.Exec("DELETE FROM permissions WHERE path LIKE '/perm-audit%' OR path LIKE '/admin/perm-audit%'")
		db.Exec("DELETE FROM menus WHERE path LIKE '/perm-audit%'")
	}
	cleanup()
	t.Cleanup(cleanup)
}

// TestPermissionWritePathsEmitDomainAudit 权限点编辑与同步各落一条领域审计事件：
// 编辑对象类型 permission、对象主键为十进制串，before/after 同形（title 原值/
// 新值）；同步是全局动作、无单一对象（object_id 固定 "0"、before 为 null、
// after 为本次统计快照）。快照使用响应实体与统计——全部载荷不含
// password/secret/token 类敏感字段。
func TestPermissionWritePathsEmitDomainAudit(t *testing.T) {
	setupPermAudit(t)
	setAuditEmitEnabled(t, true)
	capture := registerCaptureProducer(t)

	ctx := sharedaudit.WithActor(context.Background(), sharedaudit.Actor{UserID: 601, Account: "op-601"})
	db, _ := global.Database().Get(dao.DBName())
	svc := new(Service)

	p := &model.Permission{Type: attr.PermissionTypeAPI, Title: "audit-origin",
		Method: "GET", Path: "/perm-audit/origin", State: 1}
	require.NoError(t, db.Create(p).Error)

	// Modify → 1 事件：before/after 同形快照（title 原值/新值）
	modified, err := svc.Modify(ctx, p.ID, &ModifyPermissionRequest{Title: "audit-renamed", State: 0})
	require.NoError(t, err)
	require.Len(t, capture.messages, 1, "编辑应发出恰好一条领域审计事件")

	modifyEv := decodeAuditEvent(t, capture.messages[0].payload)
	assert.Equal(t, sharedevents.TopicAuditDomain, capture.messages[0].dest, "应发往领域审计 topic")
	assert.Equal(t, "permission", modifyEv.ObjectType)
	assert.Equal(t, "modify", modifyEv.ActionType)
	assert.Equal(t, strconv.FormatUint(uint64(p.ID), 10), modifyEv.ObjectID)
	assert.Equal(t, uint(601), modifyEv.ActorID, "操作者随请求上下文补全")
	var modifyBefore, modifyAfter map[string]any
	require.NoError(t, json.Unmarshal(modifyEv.Before, &modifyBefore), "before 应为对象快照")
	require.NoError(t, json.Unmarshal(modifyEv.After, &modifyAfter), "after 应为对象快照")
	assert.Equal(t, "audit-origin", modifyBefore["title"], "before.title 应为改名前值")
	assert.Equal(t, "audit-renamed", modifyAfter["title"], "after.title 应为改名后值")
	assert.Equal(t, modified.Title, modifyAfter["title"], "after 与响应实体一致")

	// Sync → action=sync、object_id 固定 "0"、before 为 null、after 为统计快照
	registry.ResetForTest()
	t.Cleanup(registry.ResetForTest)
	registry.RegisterRoutes(registry.PortAdmin, func(r *gin.Engine) {
		r.GET("/admin/perm-audit/points", func(c *gin.Context) { c.Status(http.StatusOK) })
	})

	result, err := svc.Sync(ctx)
	require.NoError(t, err)
	require.Len(t, capture.messages, 2, "同步应再发出恰好一条事件")

	syncEv := decodeAuditEvent(t, capture.messages[1].payload)
	assert.Equal(t, "permission", syncEv.ObjectType)
	assert.Equal(t, "sync", syncEv.ActionType)
	assert.Equal(t, "0", syncEv.ObjectID, "全局动作的审计对象 id 固定 0")
	assert.JSONEq(t, "null", string(syncEv.Before), "同步事件 before 应为 null")
	var syncAfter map[string]any
	require.NoError(t, json.Unmarshal(syncEv.After, &syncAfter), "同步事件 after 应为统计快照")
	assert.Equal(t, float64(result.Created), syncAfter["created"], "after 为本次同步统计")
	assert.Equal(t, float64(result.Updated), syncAfter["updated"])
	assert.Equal(t, float64(result.Exists), syncAfter["exists"])

	// 逐条断言目标 topic（不只首条），且全部载荷不含敏感字段（权限点实体无口令
	// 类字段，钉住不回归）
	for i, msg := range capture.messages {
		assert.Equal(t, sharedevents.TopicAuditDomain, msg.dest, "事件 %d 应发往领域审计 topic", i)
		assert.NotContains(t, string(msg.payload), "password", "事件 %d 载荷不得含 password", i)
		assert.NotContains(t, string(msg.payload), "secret", "事件 %d 载荷不得含 secret", i)
		assert.NotContains(t, string(msg.payload), "token", "事件 %d 载荷不得含 token", i)
	}
}

// TestPermissionAuditSkippedWhenDisabled 审计关闭（[server.admin.audit].enabled=
// false，缺省形态）时写路径不发事件——门控在平台契约处，业务写入零负担。
func TestPermissionAuditSkippedWhenDisabled(t *testing.T) {
	setupPermAudit(t)
	setAuditEmitEnabled(t, false)
	capture := registerCaptureProducer(t)

	ctx := sharedaudit.WithActor(context.Background(), sharedaudit.Actor{UserID: 601, Account: "op-601"})
	db, _ := global.Database().Get(dao.DBName())
	p := &model.Permission{Type: attr.PermissionTypeAPI, Title: "audit-off",
		Method: "GET", Path: "/perm-audit/off", State: 1}
	require.NoError(t, db.Create(p).Error)

	_, err := new(Service).Modify(ctx, p.ID, &ModifyPermissionRequest{Title: "audit-off-renamed", State: 1})
	require.NoError(t, err)
	assert.Empty(t, capture.messages, "审计关闭时不得发出任何事件")
}
