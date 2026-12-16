package consumer_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gomooth/mq"
	mqredis "github.com/gomooth/mq-redis"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/modules/audit"
	"server-api/modules/audit/consumer"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/model"
	sharedaudit "server-api/shared/audit"
	sharedevents "server-api/shared/events"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// domainTestObjectType 本用例族的行隔离标记（对象类型取专属值，用后即清——
// 表结构以模型为 DDL 权威就地 AutoMigrate，不依赖启动态迁移门控）。
const domainTestObjectType = "t-audit-domain"

func openDomainLogs(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.DomainAuditLog{}))
	cleanup := func() { db.Exec("DELETE FROM domain_audit_logs WHERE object_type = ?", domainTestObjectType) }
	cleanup()
	t.Cleanup(cleanup)
	return db
}

// setAuditEnabled 切换审计启动态门控，用例结束还原。
func setAuditEnabled(t *testing.T, enabled bool) {
	t.Helper()
	cfg := config.Current()
	old := cfg.Server.Admin.Audit.Enabled
	t.Cleanup(func() { cfg.Server.Admin.Audit.Enabled = old })
	cfg.Server.Admin.Audit.Enabled = enabled
}

func marshalEvent(t *testing.T, ev sharedaudit.Event) []byte {
	t.Helper()
	payload, err := json.Marshal(ev)
	require.NoError(t, err)
	return payload
}

// TestDomainAuditConsumerStoresEvent 领域审计全链路（miniredis 承载 redis 生产者
// 与消费引擎）：Emit 发出的事件经 events.TopicAuditDomain 由模块登记的消费者
// 落库——domain_audit_logs 新增一行，字段与事件一致（操作者取自 ctx 缺省补全、
// 前后状态原样保存、At 落 created_at）。At 取固定的过去时刻：created_at 与之
// 相等即证「At 落 created_at」——用当前时刻加容差断言，区分不了「落了 At」与
// 「零值取落库时刻」。
func TestDomainAuditConsumerStoresEvent(t *testing.T) {
	db := openDomainLogs(t)
	setAuditEnabled(t, true)

	// 消费者登记项取自 registry（engine/topic/桥接 handle 与 queuer 运行器同源）
	registry.ResetForTest()
	t.Cleanup(registry.ResetForTest)
	audit.Module.Register()
	consumers := registry.Consumers()
	require.Len(t, consumers, 1, "audit 模块应登记一个领域审计消费者")
	c := consumers[0]
	require.Equal(t, "redis", c.Engine)
	require.Equal(t, sharedevents.TopicAuditDomain, c.Topic)

	// redis 生产者/消费引擎同接 miniredis 并同库，走 Emit 的真实生产路径。
	// 生产者显式透传 Redis 连接选项：mq-redis 的 NewProducer 不读 ProducerConfig
	// 的 DB/Password（缺省连 DB 0），不透传则引擎（按配置取库）与生产者不同库。
	mr := miniredis.RunT(t)
	savedAddr := global.Config().Producer.Redis.Addr
	global.Config().Producer.Redis.Addr = mr.Addr()
	t.Cleanup(func() { global.Config().Producer.Redis.Addr = savedAddr })
	savedEngine := global.Config().Producer.Engine
	global.Config().Producer.Engine = "redis"
	t.Cleanup(func() { global.Config().Producer.Engine = savedEngine })
	mqhelper.RegisterProducer("redis", func() (mq.IProducer, error) {
		pc := global.Config().Producer.Redis
		return mqredis.NewProducer(
			mqredis.ProducerConfig{Addr: pc.Addr, Password: pc.Password, DB: pc.DB},
			mqredis.WithProducerRedisConfig(&goredis.Options{Addr: pc.Addr, Password: pc.Password, DB: pc.DB}),
		)
	})
	t.Cleanup(func() {
		_ = mqhelper.ShutdownProducer(context.Background())
		mqhelper.UnregisterProducerForTest("redis")
	})

	svr, err := mqredis.NewEngine(mqredis.EngineConfig{Addr: mr.Addr(), DB: global.Config().Producer.Redis.DB})
	require.NoError(t, err)
	require.NoError(t, svr.Register(c.Topic, mq.FuncHandler(func(ctx context.Context, msg mq.Message) error {
		return c.Handle(ctx, msg.Queue, msg.Data) // queuer 运行器的桥接回环同款
	})))
	require.NoError(t, svr.Start(context.Background()))
	t.Cleanup(func() { _ = svr.Shutdown(context.Background()) })

	ev := sharedaudit.Event{
		RequestID:  "trace-e2e",
		ActionType: "update",
		ObjectType: domainTestObjectType,
		ObjectID:   fmt.Sprintf("app-%d", time.Now().UnixNano()),
		Before:     json.RawMessage(`{"name":"old"}`),
		After:      json.RawMessage(`{"name":"new"}`),
	}
	actor := sharedaudit.Actor{UserID: 910001, Account: "e2e@t.com", IP: "203.0.113.9"}
	// 事件发生时刻取固定的过去时刻（早于落库时刻）：落库行若取了落库时刻即不相等
	ev.At = time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)
	require.NoError(t, sharedaudit.Emit(sharedaudit.WithActor(context.Background(), actor), ev))

	// 消费异步：轮询至该对象的行出现
	var rows []model.DomainAuditLog
	require.Eventually(t, func() bool {
		rows = nil
		return db.Where("object_type = ? AND object_id = ?", ev.ObjectType, ev.ObjectID).
			Find(&rows).Error == nil && len(rows) == 1
	}, 10*time.Second, 50*time.Millisecond, "事件应经消费者落库为一行")
	row := rows[0]

	assert.Equal(t, actor.UserID, row.ActorID)
	assert.Equal(t, actor.Account, row.Account)
	assert.Equal(t, actor.IP, row.IP)
	assert.Equal(t, ev.RequestID, row.RequestID)
	assert.Equal(t, ev.ActionType, row.ActionType)
	assert.Equal(t, ev.ObjectType, row.ObjectType)
	assert.Equal(t, ev.ObjectID, row.ObjectID)
	assert.JSONEq(t, string(ev.Before), row.Before)
	assert.JSONEq(t, string(ev.After), row.After)
	assert.True(t, ev.At.Equal(row.CreatedAt), "事件发生时刻 At 应原样落 created_at，got %v", row.CreatedAt)
}

// TestDomainAuditHandlerSkipsWhenAuditDisabled 审计关闭（缺省形态）时表随迁移
// 门控不建：handler 在触达数据库之前丢弃事件并返回 nil——功能关闭不构成消费
// 失败（不进重试与失败落库）。同时把连接指向不可达：若仍触达 DAO 必然报错。
func TestDomainAuditHandlerSkipsWhenAuditDisabled(t *testing.T) {
	openDomainLogs(t)
	setAuditEnabled(t, false)
	useUnreachableAuditDB(t)

	payload := marshalEvent(t, sharedaudit.Event{
		ActionType: "create", ObjectType: domainTestObjectType, ObjectID: "disabled",
	})
	err := consumer.DomainAuditHandler.Handle(context.Background(),
		mq.Message{Queue: sharedevents.TopicAuditDomain, Data: payload})
	assert.NoError(t, err, "审计关闭应丢弃事件而非报错")
}

// TestDomainAuditHandlerRejectsInvalidPayload 非法载荷返回错误（交平台重试与
// 失败落库——审计事件丢失必须可见），不落库。
func TestDomainAuditHandlerRejectsInvalidPayload(t *testing.T) {
	db := openDomainLogs(t)
	setAuditEnabled(t, true)

	err := consumer.DomainAuditHandler.Handle(context.Background(),
		mq.Message{Queue: sharedevents.TopicAuditDomain, Data: []byte("not-json")})
	assert.Error(t, err, "非法载荷应返回错误")

	var n int64
	require.NoError(t, db.Model(&model.DomainAuditLog{}).
		Where("object_type = ?", domainTestObjectType).Count(&n).Error)
	assert.Zero(t, n, "非法载荷不应落库")
}

// TestDomainAuditHandlerReturnsStoreError 落库失败向上返回错误（平台据此重试、
// 耗尽后落 failed_listener）——领域审计走 MQ 的意义即失败不静默丢失。
func TestDomainAuditHandlerReturnsStoreError(t *testing.T) {
	openDomainLogs(t)
	setAuditEnabled(t, true)
	useUnreachableAuditDB(t)

	payload := marshalEvent(t, sharedaudit.Event{
		ActionType: "create", ObjectType: domainTestObjectType, ObjectID: "ghost",
	})
	err := consumer.DomainAuditHandler.Handle(context.Background(),
		mq.Message{Queue: sharedevents.TopicAuditDomain, Data: payload})
	assert.Error(t, err, "落库失败应返回错误")
}

// TestDomainAuditHandlerFillsTimeWhenAtZero 事件未带发生时刻（at 零值）时以
// 落库时刻记 created_at；未提供的快照统一存空字符串。
func TestDomainAuditHandlerFillsTimeWhenAtZero(t *testing.T) {
	db := openDomainLogs(t)
	setAuditEnabled(t, true)

	payload := marshalEvent(t, sharedaudit.Event{
		ActorID: 910002, Account: "noat@t.com", IP: "127.0.0.1", RequestID: "trace-noat",
		ActionType: "create", ObjectType: domainTestObjectType, ObjectID: "no-at",
		After: json.RawMessage(`{"name":"new"}`),
	})
	before := time.Now()
	require.NoError(t, consumer.DomainAuditHandler.Handle(context.Background(),
		mq.Message{Queue: sharedevents.TopicAuditDomain, Data: payload}))

	var rows []model.DomainAuditLog
	require.NoError(t, db.Where("object_type = ? AND object_id = ?", domainTestObjectType, "no-at").Find(&rows).Error)
	require.Len(t, rows, 1)
	row := rows[0]
	assert.Equal(t, uint(910002), row.ActorID)
	assert.Equal(t, "noat@t.com", row.Account)
	assert.Equal(t, "127.0.0.1", row.IP)
	assert.Equal(t, "trace-noat", row.RequestID)
	assert.Equal(t, "create", row.ActionType)
	assert.Empty(t, row.Before, "未提供的前状态应存空字符串")
	assert.JSONEq(t, `{"name":"new"}`, row.After)
	assert.WithinDuration(t, before, row.CreatedAt, time.Second, "At 零值应以落库时刻记 created_at")
}

// TestDomainAuditHandlerStoresOversizedSnapshot 超过 4096 字节的前后状态快照照常
// 落库并原样读回：快照列不限长（text），大对象的状态快照不得因列长写入失败
// （失败即进重试与 failed_listener，审计行等于丢失）。SQLite 不强制 varchar
// 长度，列类型的守护在 TestDomainLogsSnapshotColumnsAreText；本用例在
// PostgreSQL / MySQL 档上对定长列直接红。
func TestDomainAuditHandlerStoresOversizedSnapshot(t *testing.T) {
	db := openDomainLogs(t)
	setAuditEnabled(t, true)

	big := strings.Repeat("x", 8192)
	ev := sharedaudit.Event{
		ActionType: "update",
		ObjectType: domainTestObjectType,
		ObjectID:   "oversized",
		Before:     json.RawMessage(`{"name":"` + big + `"}`),
		After:      json.RawMessage(`{"name":"` + big + `"}`),
	}
	require.Greater(t, len(ev.Before), 4096, "前状态快照应超过旧列长 4096 字节")
	require.Greater(t, len(ev.After), 4096, "后状态快照应超过旧列长 4096 字节")

	require.NoError(t, consumer.DomainAuditHandler.Handle(context.Background(),
		mq.Message{Queue: sharedevents.TopicAuditDomain, Data: marshalEvent(t, ev)}))

	var rows []model.DomainAuditLog
	require.NoError(t, db.Where("object_type = ? AND object_id = ?", ev.ObjectType, ev.ObjectID).Find(&rows).Error)
	require.Len(t, rows, 1, "超限快照应落库为一行")
	assert.Equal(t, string(ev.Before), rows[0].Before, "前状态快照应原样读回")
	assert.Equal(t, string(ev.After), rows[0].After, "后状态快照应原样读回")
}

// TestDomainAuditHandlerNormalizesMissingAndNullSnapshots 快照归一：缺失的 before/
// after（载荷为 JSON null）与显式 null 在库里是同一形态——统一存空字符串，不把
// 字面量 "null" 当作状态快照；有内容的快照原样保存。
func TestDomainAuditHandlerNormalizesMissingAndNullSnapshots(t *testing.T) {
	db := openDomainLogs(t)
	setAuditEnabled(t, true)

	require.NoError(t, consumer.DomainAuditHandler.Handle(context.Background(),
		mq.Message{Queue: sharedevents.TopicAuditDomain, Data: marshalEvent(t, sharedaudit.Event{
			ActionType: "update", ObjectType: domainTestObjectType, ObjectID: "normalize",
			After: json.RawMessage(`null`), // 显式 null
		})}))

	var rows []model.DomainAuditLog
	require.NoError(t, db.Where("object_type = ? AND object_id = ?", domainTestObjectType, "normalize").Find(&rows).Error)
	require.Len(t, rows, 1)
	assert.Empty(t, rows[0].Before, "缺失的快照应存空字符串")
	assert.Empty(t, rows[0].After, "显式 JSON null 的快照应与缺失同形态（空字符串）")
}

// TestDomainAuditHandlerRejectsMissingTypeFields ObjectType 或 ActionType 为空的
// 事件返回错误、不入库：空行无法按对象检索，等于审计噪声；拒绝后交平台重试与
// 失败落库，丢失可见。
func TestDomainAuditHandlerRejectsMissingTypeFields(t *testing.T) {
	db := openDomainLogs(t)
	setAuditEnabled(t, true)

	for name, ev := range map[string]sharedaudit.Event{
		"缺 ObjectType":   {ActionType: "create", ObjectID: "missing-type"},
		"缺 ActionType":   {ObjectType: domainTestObjectType, ObjectID: "missing-type"},
		"两者皆缺":           {ObjectID: "missing-type"},
		"ObjectType 纯空白": {ActionType: "create", ObjectType: "  ", ObjectID: "missing-type"},
		"ActionType 纯空白": {ActionType: "\t", ObjectType: domainTestObjectType, ObjectID: "missing-type"},
	} {
		t.Run(name, func(t *testing.T) {
			err := consumer.DomainAuditHandler.Handle(context.Background(),
				mq.Message{Queue: sharedevents.TopicAuditDomain, Data: marshalEvent(t, ev)})

			require.Error(t, err, "缺对象类型或动作类型的事件应返回错误")
			assert.Contains(t, err.Error(), "audit domain consumer", "错误应带消费者前缀便于定位")
		})
	}

	var n int64
	require.NoError(t, db.Model(&model.DomainAuditLog{}).Where("object_id = ?", "missing-type").Count(&n).Error)
	assert.Zero(t, n, "缺字段的事件不应落库")
}

// useUnreachableAuditDB 把 audit 模块的连接名指向不存在的连接（测试配置无
// [modules.audit] 段时建段），用例结束还原。
func useUnreachableAuditDB(t *testing.T) {
	t.Helper()
	cfg := config.Current()
	if cfg.Modules == nil {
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
}
