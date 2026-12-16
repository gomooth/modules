package audit

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/gomooth/mq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/mqhelper"
	sharedevents "server-api/shared/events"
)

// TestActorRoundTrip WithActor 注入后 ActorFrom 取回一致；未注入时 ok=false。
func TestActorRoundTrip(t *testing.T) {
	want := Actor{UserID: 7, Account: "a@t.com", IP: "203.0.113.9"}

	got, ok := ActorFrom(WithActor(context.Background(), want))
	assert.True(t, ok, "注入后应可取回")
	assert.Equal(t, want, got)

	_, ok = ActorFrom(context.Background())
	assert.False(t, ok, "未注入时 ok=false")
}

// captureProducer 记录式假生产者（mqhelper 测试注册形态：RegisterProducer 登记
// 工厂、用例结束 UnregisterProducerForTest 反注册并复位懒构造单例）——Emit 同步
// 调用 Produce，无并发，字段免锁。
type captureProducer struct {
	dest string
	msg  []byte
}

func (p *captureProducer) Start(context.Context) error    { return nil }
func (p *captureProducer) Shutdown(context.Context) error { return nil }
func (p *captureProducer) Produce(_ context.Context, dest string, message []byte, _ ...mq.ProduceOption) error {
	p.dest, p.msg = dest, message
	return nil
}
func (p *captureProducer) ProduceBatch(context.Context, string, [][]byte, ...mq.ProduceOption) error {
	return nil
}

// registerCaptureProducer 登记录录式假生产者并把 [producer].engine 指向它（用例
// 结束还原配置、反注册、复位单例）。
func registerCaptureProducer(t *testing.T) *captureProducer {
	t.Helper()

	const engine = "test-audit-emit"
	p := &captureProducer{}
	mqhelper.RegisterProducer(engine, func() (mq.IProducer, error) { return p, nil })
	t.Cleanup(func() { mqhelper.UnregisterProducerForTest(engine) })

	saved := global.Config().Producer.Engine
	global.Config().Producer.Engine = engine
	t.Cleanup(func() { global.Config().Producer.Engine = saved })
	return p
}

// setAuditEmitEnabled 切换审计启动态门控（Emit 与落库消费者同一门控），用例
// 结束还原。
func setAuditEmitEnabled(t *testing.T, enabled bool) {
	t.Helper()
	cfg := global.Config()
	old := cfg.Server.Admin.Audit.Enabled
	t.Cleanup(func() { cfg.Server.Admin.Audit.Enabled = old })
	cfg.Server.Admin.Audit.Enabled = enabled
}

// TestEmitGateFollowsAuditEnabled 审计关闭（[server.admin.audit].enabled=false，
// 缺省形态）时 Emit 直接返回 nil、不发消息——与落库消费者同一门控（表随迁移门控
// 不建，发出的事件只会被消费者丢弃）；审计开启时照常发出。开/关两种启动态各
// 一例。
func TestEmitGateFollowsAuditEnabled(t *testing.T) {
	captured := registerCaptureProducer(t)
	ev := Event{ActionType: "create", ObjectType: "app", ObjectID: "app-1"}

	setAuditEmitEnabled(t, false)
	require.NoError(t, Emit(context.Background(), ev), "审计关闭不是错误")
	assert.Nil(t, captured.msg, "审计关闭时不得发出事件")

	setAuditEmitEnabled(t, true)
	require.NoError(t, Emit(context.Background(), ev))
	assert.NotEmpty(t, captured.msg, "审计开启时应发出事件")
	assert.Equal(t, sharedevents.TopicAuditDomain, captured.dest)
}

// TestEmitFillsActorAndTime Emit 缺省补全：事件只带动作与对象 → 载荷的
// actorId/account/ip 取自 ctx 中的 Actor，at 非零，发往领域审计 topic。
func TestEmitFillsActorAndTime(t *testing.T) {
	captured := registerCaptureProducer(t)
	setAuditEmitEnabled(t, true)
	before := time.Now()

	actor := Actor{UserID: 7, Account: "a@t.com", IP: "203.0.113.9"}
	err := Emit(WithActor(context.Background(), actor),
		Event{ActionType: "create", ObjectType: "app", ObjectID: "app-1"})
	require.NoError(t, err)

	assert.Equal(t, sharedevents.TopicAuditDomain, captured.dest, "应发往领域审计 topic")

	var got map[string]any
	require.NoError(t, json.Unmarshal(captured.msg, &got), "载荷应为合法 JSON")
	assert.Equal(t, float64(actor.UserID), got["actorId"], "actorId 应取自 ctx 的 Actor")
	assert.Equal(t, actor.Account, got["account"], "account 应取自 ctx 的 Actor")
	assert.Equal(t, actor.IP, got["ip"], "ip 应取自 ctx 的 Actor")
	assert.Equal(t, "create", got["actionType"])
	assert.Equal(t, "app", got["objectType"])
	assert.Equal(t, "app-1", got["objectId"])

	at, ok := got["at"].(string)
	require.True(t, ok, "at 应序列化为时间字符串")
	parsed, err := time.Parse(time.RFC3339Nano, at)
	require.NoError(t, err)
	assert.False(t, parsed.IsZero(), "at 应被补全为非零时刻")
	assert.False(t, parsed.Before(before), "at 不应早于发送前时刻")
}

// TestEmitKeepsExplicitActorAndTime 事件自带的操作者与时刻原样发出：显式给定
// 的操作者不被请求 ctx 的 Actor 覆盖或拼接（避免拼出不存在的主体），At 非零
// 不补当前时刻。
func TestEmitKeepsExplicitActorAndTime(t *testing.T) {
	captured := registerCaptureProducer(t)
	setAuditEmitEnabled(t, true)

	want := Actor{UserID: 9, Account: "system", IP: "127.0.0.1"}
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	ctx := WithActor(context.Background(), Actor{UserID: 1, Account: "request@t.com", IP: "203.0.113.1"})

	require.NoError(t, Emit(ctx, Event{
		ActorID: want.UserID, Account: want.Account, IP: want.IP,
		ActionType: "delete", ObjectType: "app", ObjectID: "app-1", At: at,
	}))

	var got Event
	require.NoError(t, json.Unmarshal(captured.msg, &got))
	assert.Equal(t, want, Actor{UserID: got.ActorID, Account: got.Account, IP: got.IP},
		"显式操作者应原样发出，不被 ctx 的 Actor 覆盖")
	assert.True(t, at.Equal(got.At), "显式 At 应原样发出，got %v", got.At)
}

// TestEmitWithoutProducerReturnsError 生产者不可用时 Emit 返回错误而非 panic
// （调用方据此记 Warn 继续业务写入）：engine 指向未登记的生产者工厂，或
// engine 未配置（哨兵 ErrProducerNotConfigured）。
func TestEmitWithoutProducerReturnsError(t *testing.T) {
	setAuditEmitEnabled(t, true) // 审计开启才会走到取生产者
	// 复位懒构造单例：上一用例的存活实例会短路 GetProducer 的查表报错
	const engine = "test-audit-emit"
	mqhelper.UnregisterProducerForTest(engine)
	saved := global.Config().Producer.Engine
	t.Cleanup(func() { global.Config().Producer.Engine = saved })

	global.Config().Producer.Engine = "audit-test-unregistered-producer"
	err := Emit(context.Background(), Event{ActionType: "create"})
	assert.Error(t, err, "engine 指向未登记的生产者时应返回错误")

	global.Config().Producer.Engine = ""
	err = Emit(context.Background(), Event{ActionType: "create"})
	assert.ErrorIs(t, err, mqhelper.ErrProducerNotConfigured, "engine 未配置应返回哨兵错误")
}

// TestEmitChangeMarshalsSnapshots 创建事件：before 为 nil 时序列化为 null，after 为对象快照。
func TestEmitChangeMarshalsSnapshots(t *testing.T) {
	setAuditEmitEnabled(t, true)
	p := registerCaptureProducer(t)

	require.NoError(t, EmitChange(context.Background(), "environment", "12", "environment.create", nil, map[string]any{"replicas": 3}))

	var ev Event
	require.NoError(t, json.Unmarshal(p.msg, &ev))
	assert.Equal(t, "environment", ev.ObjectType)
	assert.Equal(t, "12", ev.ObjectID)
	assert.Equal(t, "environment.create", ev.ActionType)
	assert.JSONEq(t, "null", string(ev.Before))
	assert.JSONEq(t, `{"replicas":3}`, string(ev.After))
}

// TestEmitChangeDelegatesToEmit EmitChange 其余字段交给 Emit：审计关闭时同样
// 不发消息、返回 nil；审计开启时操作者取自 ctx（与 Emit 的门控、Actor 补全
// 行为一致）。
func TestEmitChangeDelegatesToEmit(t *testing.T) {
	captured := registerCaptureProducer(t)
	actor := Actor{UserID: 7, Account: "a@t.com", IP: "203.0.113.9"}
	ctx := WithActor(context.Background(), actor)

	setAuditEmitEnabled(t, false)
	require.NoError(t, EmitChange(ctx, "environment", "12", "environment.update", nil, nil), "审计关闭不是错误")
	assert.Nil(t, captured.msg, "审计关闭时不得发出事件")

	setAuditEmitEnabled(t, true)
	require.NoError(t, EmitChange(ctx, "environment", "12", "environment.update", nil, nil))

	var got Event
	require.NoError(t, json.Unmarshal(captured.msg, &got))
	assert.Equal(t, sharedevents.TopicAuditDomain, captured.dest, "应发往领域审计 topic")
	assert.Equal(t, actor, Actor{UserID: got.ActorID, Account: got.Account, IP: got.IP}, "操作者应取自 ctx 的 Actor")
}

// TestEmitChangeRejectsUnmarshalableSnapshot 快照不可序列化时返回错误且不发
// 消息（静默降级为 null 会让审计行缺失前/后状态而不自知）——调用方据此记
// Warn，不影响已完成的写操作。
func TestEmitChangeRejectsUnmarshalableSnapshot(t *testing.T) {
	setAuditEmitEnabled(t, true)
	captured := registerCaptureProducer(t)

	err := EmitChange(context.Background(), "environment", "12", "environment.update",
		map[string]any{"spec": make(chan int)}, nil)

	assert.Error(t, err, "快照不可序列化时应返回错误")
	assert.Nil(t, captured.msg, "快照序列化失败时不得发出事件")
}

// TestEmitChangeSkipsSnapshotMarshalWhenDisabled 审计关闭时 EmitChange 不先序列化
// 快照：门控提前到序列化之前，不可序列化的快照在审计关闭时也不报错（序列化的
// 开销与失败都只在审计真正开启时才有意义）。
func TestEmitChangeSkipsSnapshotMarshalWhenDisabled(t *testing.T) {
	captured := registerCaptureProducer(t)
	setAuditEmitEnabled(t, false)

	err := EmitChange(context.Background(), "environment", "12", "environment.update",
		map[string]any{"spec": make(chan int)}, nil)

	assert.NoError(t, err, "审计关闭时不可序列化的快照不是错误")
	assert.Nil(t, captured.msg, "审计关闭时不得发出事件")
}
