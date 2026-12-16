package roles

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/gomooth/mq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
	sharedaudit "server-api/shared/audit"
	sharedevents "server-api/shared/events"
)

// —— 角色写路径领域审计（建/改/删/授权替换/用户分配经平台契约发出事件）——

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

	const engine = "test-rbac-roles-audit"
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

// TestRoleWritePathsEmitDomainAudit 角色写路径各落一条领域审计事件：角色类路径
// （建/改/删/授权替换）对象类型 role、对象主键为十进制串；用户分配类路径对象
// 是被调整的用户（object_type=user，object_id=目标用户 id）。建号 before 为
// null、after 为响应快照；改名 modify 的 before/after 同形（title 原值/新值）；
// 授权替换与两类用户分配的 before/after 为同形 id 集快照（空集为空数组非
// null）；软删 delete 的 after 为 null。快照使用响应实体与 id 集——全部载荷
// 不含 password/secret/token 类敏感字段。
func TestRoleWritePathsEmitDomainAudit(t *testing.T) {
	setupRoles(t)
	setAuditEmitEnabled(t, true)
	capture := registerCaptureProducer(t)

	ctx := sharedaudit.WithActor(context.Background(), sharedaudit.Actor{UserID: 601, Account: "op-601"})
	// 授权边界预检的操作者资格走 super 短路（601 此前不持任何权限点）
	bindSuper(t, 601)
	svc := new(Service)

	// Create → 1 事件：before 为 null、after.title 等于建号值
	created, err := svc.Create(ctx, &CreateRequest{Title: "svc-roles-audit", Remark: "审计建号", State: 1, DataScope: 1})
	require.NoError(t, err)
	require.Len(t, capture.messages, 1, "建号应发出恰好一条领域审计事件")

	createEv := decodeAuditEvent(t, capture.messages[0].payload)
	assert.Equal(t, sharedevents.TopicAuditDomain, capture.messages[0].dest, "应发往领域审计 topic")
	assert.Equal(t, "role", createEv.ObjectType)
	assert.Equal(t, "create", createEv.ActionType)
	assert.Equal(t, strconv.FormatUint(uint64(created.ID), 10), createEv.ObjectID)
	assert.Equal(t, uint(601), createEv.ActorID, "操作者随请求上下文补全")
	assert.JSONEq(t, "null", string(createEv.Before), "建号事件 before 应为 null")
	var createAfter map[string]any
	require.NoError(t, json.Unmarshal(createEv.After, &createAfter), "建号事件 after 应为对象快照")
	assert.Equal(t, "svc-roles-audit", createAfter["title"], "after.title 应等于建号值")

	// Modify → action=modify、before/after 同形快照（title 原值/新值）
	_, err = svc.Modify(ctx, created.ID, &ModifyRequest{CreateRequest{
		Title: "svc-roles-audit2", Remark: "审计改名", State: 1, DataScope: 1,
	}})
	require.NoError(t, err)
	require.Len(t, capture.messages, 2, "修改应再发出恰好一条事件")

	modifyEv := decodeAuditEvent(t, capture.messages[1].payload)
	assert.Equal(t, "role", modifyEv.ObjectType)
	assert.Equal(t, "modify", modifyEv.ActionType)
	assert.Equal(t, strconv.FormatUint(uint64(created.ID), 10), modifyEv.ObjectID)
	var modifyBefore, modifyAfter map[string]any
	require.NoError(t, json.Unmarshal(modifyEv.Before, &modifyBefore))
	require.NoError(t, json.Unmarshal(modifyEv.After, &modifyAfter))
	assert.Equal(t, "svc-roles-audit", modifyBefore["title"], "before.title 应为改名前值")
	assert.Equal(t, "svc-roles-audit2", modifyAfter["title"], "after.title 应为改名后值")

	// ReplaceAuthorization → action=replace_authorization、before/after 为同形
	// 授权快照 {menuIds, permissionIds}（替换前空集为空数组非 null）
	db, _ := global.Database().Get(dao.DBName())
	perm := &model.Permission{Type: attr.PermissionTypeAPI, Title: "audit-p",
		Method: "GET", Path: "/admin/rbac/svc-audit-p", State: 1}
	require.NoError(t, db.Create(perm).Error)
	t.Cleanup(func() { db.Exec("DELETE FROM permissions WHERE id = ?", perm.ID) })

	require.NoError(t, svc.ReplaceAuthorization(ctx, 601, created.ID,
		&AuthorizationSnapshot{PermissionIDs: []uint{perm.ID}}))
	require.Len(t, capture.messages, 3, "授权替换应再发出恰好一条事件")

	replaceEv := decodeAuditEvent(t, capture.messages[2].payload)
	assert.Equal(t, "role", replaceEv.ObjectType)
	assert.Equal(t, "replace_authorization", replaceEv.ActionType)
	assert.Equal(t, strconv.FormatUint(uint64(created.ID), 10), replaceEv.ObjectID)
	var replaceBefore, replaceAfter struct {
		MenuIDs       []uint `json:"menuIds"`
		PermissionIDs []uint `json:"permissionIds"`
	}
	require.NoError(t, json.Unmarshal(replaceEv.Before, &replaceBefore), "before 应为授权快照对象")
	require.NoError(t, json.Unmarshal(replaceEv.After, &replaceAfter), "after 应为授权快照对象")
	assert.NotNil(t, replaceBefore.MenuIDs, "空集快照应为空数组而非 null")
	assert.NotNil(t, replaceBefore.PermissionIDs, "空集快照应为空数组而非 null")
	assert.Empty(t, replaceBefore.MenuIDs, "替换前无菜单绑定")
	assert.Empty(t, replaceBefore.PermissionIDs, "替换前无权限点绑定")
	assert.Equal(t, []uint{perm.ID}, replaceAfter.PermissionIDs, "after 为替换后的实际授权")
	assert.Empty(t, replaceAfter.MenuIDs)

	// ReplaceUserRoles → object_type=user、object_id=目标用户 id、before/after
	// 为同形 {roleIds} 快照
	require.NoError(t, svc.ReplaceUserRoles(ctx, 601, 602, []uint{created.ID}))
	require.Len(t, capture.messages, 4, "用户-角色替换应再发出恰好一条事件")

	userRolesEv := decodeAuditEvent(t, capture.messages[3].payload)
	assert.Equal(t, "user", userRolesEv.ObjectType)
	assert.Equal(t, "replace_user_roles", userRolesEv.ActionType)
	assert.Equal(t, "602", userRolesEv.ObjectID, "对象 id 应为目标用户 id")
	var userRolesBefore, userRolesAfter struct {
		RoleIDs []uint `json:"roleIds"`
	}
	require.NoError(t, json.Unmarshal(userRolesEv.Before, &userRolesBefore), "before 应为 {roleIds} 快照")
	require.NoError(t, json.Unmarshal(userRolesEv.After, &userRolesAfter), "after 应为 {roleIds} 快照")
	assert.NotNil(t, userRolesBefore.RoleIDs, "空集快照应为空数组而非 null")
	assert.Empty(t, userRolesBefore.RoleIDs, "替换前 602 无绑定角色")
	assert.Equal(t, []uint{created.ID}, userRolesAfter.RoleIDs, "after 为替换后的实际绑定")

	// Delete → action=delete、before 有值、after 为 null
	require.NoError(t, svc.Delete(ctx, created.ID))
	require.Len(t, capture.messages, 5, "删除应再发出恰好一条事件")

	deleteEv := decodeAuditEvent(t, capture.messages[4].payload)
	assert.Equal(t, "role", deleteEv.ObjectType)
	assert.Equal(t, "delete", deleteEv.ActionType)
	assert.Equal(t, strconv.FormatUint(uint64(created.ID), 10), deleteEv.ObjectID)
	assert.NotEqual(t, "null", string(deleteEv.Before), "删除事件 before 应有值")
	assert.JSONEq(t, "null", string(deleteEv.After), "删除事件 after 应为 null")

	// 逐条断言目标 topic（不只首条），且全部载荷不含敏感字段（rbac 实体无口令
	// 类字段，钉住不回归）
	for i, msg := range capture.messages {
		assert.Equal(t, sharedevents.TopicAuditDomain, msg.dest, "事件 %d 应发往领域审计 topic", i)
		assert.NotContains(t, string(msg.payload), "password", "事件 %d 载荷不得含 password", i)
		assert.NotContains(t, string(msg.payload), "secret", "事件 %d 载荷不得含 secret", i)
		assert.NotContains(t, string(msg.payload), "token", "事件 %d 载荷不得含 token", i)
	}
}

// TestRoleAuditSkippedWhenDisabled 审计关闭（[server.admin.audit].enabled=false，
// 缺省形态）时写路径不发事件——门控在平台契约处，业务写入零负担。
func TestRoleAuditSkippedWhenDisabled(t *testing.T) {
	setupRoles(t)
	setAuditEmitEnabled(t, false)
	capture := registerCaptureProducer(t)

	ctx := sharedaudit.WithActor(context.Background(), sharedaudit.Actor{UserID: 601, Account: "op-601"})
	_, err := new(Service).Create(ctx, &CreateRequest{Title: "svc-roles-audit-off", State: 1, DataScope: 1})
	require.NoError(t, err)
	assert.Empty(t, capture.messages, "审计关闭时不得发出任何事件")
}
