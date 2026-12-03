package bootstrap

import (
	"context"
	"log"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gomooth/mq"
	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/internal/telemetry"
	"server-api/testhelper"
)

// TestMain 统一初始化集成测试环境。无数据库时跳过整个包，而非视为失败。
func TestMain(m *testing.M) {
	if err := testhelper.SetupTestWithDB(); err != nil {
		log.Printf("skip boot tests: db unavailable: %v", err)
		os.Exit(0)
	}
	// bootstrap.Command 会完整重跑 initialize（含 DB 注册），
	// 先注销探测性注册，避免 "platform database duplicate registration"
	_ = global.Database().Unregister("platform")

	// 测试配置内存态开 trace（SampleRatio=1 全采样）：initialize 会重解析
	// 配置文件（无 [app.trace] 段，Enabled=false），而 Init 遇关闭配置不拆
	// 既有 provider（Init 契约），故此处装配的 provider 贯穿整个测试进程。
	// provider 的进程生命周期 = TestMain 装配 + 各用例
	// Release 链关闭 + 用例 cleanup 重建（TestCommandRegistryAndRelease
	// 先例）——不再恒活。
	config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 1}
	if err := telemetry.Init(); err != nil {
		log.Fatalf("telemetry init failed: %v", err)
	}

	code := m.Run()
	testhelper.Cleanup()
	os.Exit(code)
}

// TestCommandRegistryAndRelease 单次 Command 调用验证四个契约
// （global.Release 为进程终态，单进程内 Command 只能调用一次，故合并）：
//  1. 命令经 registry 发现并执行，args 以 map 形态透传；
//  2. 命令执行失败 → Command 返回错误（一次性命令是批任务语义，失败必须
//     上抛 exit 非零——原实现只记日志吞掉，CI/脚本消费方拿到假成功）；
//  3. 执行后调用 global.Release 释放资源（含失败路径——资源不因命令失败泄漏）；
//  4. cmd 根 span 契约（执行 ctx 挂 recording span）。
func TestCommandRegistryAndRelease(t *testing.T) {
	// 复位全局态：global.Release 为进程终态语义（第二迭代 RegisterRelease
	// 撞生命周期倒置 panic）；registry 查重 skip 会让第二迭代执行第一迭代
	// 的旧闭包（旧 t 上断言即 goroutine-after-completed panic）
	t.Cleanup(func() {
		global.ResetForTest()
		registry.ResetForTest()
		// 按 TestMain 同款重建 trace provider：第一迭代的 Release 链将其
		// Shutdown（Command 的释放契约是产品语义），而第二迭代 initialize
		// 重解析配置 Trace 关闭、Init 遇关闭不重建——无人重建则 span 不
		// recording。Enabled 内存态置回后再 Init（Init 重建已关 provider）。
		config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 1}
		if err := telemetry.Init(); err != nil {
			t.Errorf("复跑迭代间重建 trace provider 失败（后续 span 断言将失效）: %v", err)
		}
	})
	called := make(chan struct{}, 1)
	registry.RegisterCommand(registry.Command{
		Name: "test-registry-cmd",
		Run: func(ctx context.Context, args map[string]string) error {
			assert.Equal(t, "v1", args["k1"])
			// cmd 根 span 契约（tracer "cmd"、span 名 "cmd <name>"）：
			// 执行 ctx 应挂 recording span
			assert.True(t, trace.SpanFromContext(ctx).IsRecording(),
				"cmd 执行 ctx 应含 recording 根 span")
			called <- struct{}{}
			return xerror.New("boom: command body failure")
		},
	})

	released := false
	global.RegisterRelease(func(ctx context.Context) error {
		released = true
		return nil
	})

	confPath, err := testhelper.ConfigPathOrExample()
	require.NoError(t, err)

	assert.Error(t, Command(Param{
		ConfigFilename: confPath,
		CMDParam: &CMDBootParam{
			Name: "test-registry-cmd",
			Args: []string{"k1:v1"},
		},
	}), "命令执行失败必须上抛（一次性命令失败 → exit 非零）")

	select {
	case <-called:
		// 命令已经 registry 执行
	case <-time.After(3 * time.Second):
		t.Fatal("命令未经 registry 执行")
	}

	assert.True(t, released, "Command 返回前应执行 global.Release")
}

// TestCommandUnknownNameFails 未知名命令必须失败上抛（fail loud）：
// -cmd.name 拼错（如 rbac:sync-permssions）若 exit 0，CI/脚本消费方拿到
// 假成功，故障转移到运行期别处以 fail-secure 拒绝的形态爆发。
func TestCommandUnknownNameFails(t *testing.T) {
	t.Cleanup(func() {
		global.ResetForTest()
		registry.ResetForTest()
		config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 1}
		if err := telemetry.Init(); err != nil {
			t.Errorf("复跑迭代间重建 trace provider 失败: %v", err)
		}
	})

	confPath, err := testhelper.ConfigPathOrExample()
	require.NoError(t, err)

	err = Command(Param{
		ConfigFilename: confPath,
		CMDParam:       &CMDBootParam{Name: "no-such-command"},
	})

	assert.Error(t, err, "未知名命令必须报错（拼错名 exit 0 = 假成功）")
	assert.Contains(t, err.Error(), "no-such-command", "错误信息应点名未知名命令")
}

// TestCommand_PanicReturnsError 命令体 panic 必须被捕获并转为失败上抛
// （批任务语义：非零退出），进程不得崩溃——原实现 panic 直接杀进程，
// 仅 stderr 可见、日志采集通道不可达。
func TestCommand_PanicReturnsError(t *testing.T) {
	t.Cleanup(func() {
		global.ResetForTest()
		registry.ResetForTest()
		config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 1}
		if err := telemetry.Init(); err != nil {
			t.Errorf("复跑迭代间重建 trace provider 失败: %v", err)
		}
	})

	registry.RegisterCommand(registry.Command{
		Name: "test-panic-cmd",
		Run: func(context.Context, map[string]string) error {
			panic("cmd body panic")
		},
	})

	confPath, err := testhelper.ConfigPathOrExample()
	require.NoError(t, err)

	// 进程不崩（本断言可达即证 recover 生效）+ panic 转失败上抛
	runErr := Command(Param{
		ConfigFilename: confPath,
		CMDParam: &CMDBootParam{
			Name: "test-panic-cmd",
		},
	})
	require.Error(t, runErr, "panic 命令必须转为失败上抛（exit 非零语义）")
	assert.Contains(t, runErr.Error(), "panic", "失败信息应含 panic 语义")
	assert.Contains(t, runErr.Error(), "cmd body panic", "失败信息应含 panic 值")
}

// fakeCmdProducer 记录 Shutdown 调用的假生产者（用于一次性命令收尾断言）。
// 关闭以 close 通知：重复调用 Shutdown 不阻塞、不丢信号，等待方与关闭方
// 之间由 channel 关闭建立 happens-before 边。
type fakeCmdProducer struct {
	closed    chan struct{}
	closeOnce sync.Once
}

func newFakeCmdProducer() *fakeCmdProducer {
	return &fakeCmdProducer{closed: make(chan struct{})}
}

func (f *fakeCmdProducer) Start(ctx context.Context) error { return nil }
func (f *fakeCmdProducer) Shutdown(ctx context.Context) error {
	f.closeOnce.Do(func() { close(f.closed) })
	return nil
}
func (f *fakeCmdProducer) Produce(ctx context.Context, dest string, message []byte, opts ...mq.ProduceOption) error {
	return nil
}
func (f *fakeCmdProducer) ProduceBatch(ctx context.Context, dest string, messages [][]byte, opts ...mq.ProduceOption) error {
	return nil
}

// TestCommandShutsDownProducer 一次性命令返回前必须优雅关闭消息生产者（与 Boot 同构）。
func TestCommandShutsDownProducer(t *testing.T) {
	// 前置复位生产者单例态：同进程先行的 Command 用例经收尾链已把生产者
	// 置为关闭态，不复位则本用例的懒构造直接报 "mq producer is shut down"
	mqhelper.UnregisterProducerForTest("test-cmd-producer")
	t.Cleanup(func() {
		mqhelper.UnregisterProducerForTest("test-cmd-producer")
		global.ResetForTest()
		registry.ResetForTest()
		config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 1}
		if err := telemetry.Init(); err != nil {
			t.Errorf("复跑迭代间重建 trace provider 失败: %v", err)
		}
	})

	fp := newFakeCmdProducer()
	mqhelper.RegisterProducer("test-cmd-producer", func() (mq.IProducer, error) {
		return fp, nil
	})
	savedEngine := config.Current().Producer.Engine
	t.Cleanup(func() { config.Current().Producer.Engine = savedEngine })
	registry.RegisterCommand(registry.Command{
		Name: "test-producer-cmd",
		Run: func(ctx context.Context, args map[string]string) error {
			// initialize 会重解析配置，故在命令体内指向假生产者引擎后再触发懒构造
			config.Current().Producer.Engine = "test-cmd-producer"
			_, err := mqhelper.GetProducer()
			return err
		},
	})

	confPath, err := testhelper.ConfigPathOrExample()
	require.NoError(t, err)

	err = Command(Param{
		ConfigFilename: confPath,
		CMDParam: &CMDBootParam{
			Name: "test-producer-cmd",
		},
	})
	require.NoError(t, err)

	select {
	case <-fp.closed:
	default:
		t.Fatal("命令返回前应关闭消息生产者")
	}

	_, err = mqhelper.GetProducer()
	assert.Error(t, err, "命令结束后生产者应处于关闭态")
}

// TestParseCMDArgs 一次性命令参数解析：每个开关只承载一条 key:value，按首个
// 冒号切分；多个参数靠重复写开关传入。逗号拼接的写法不拆分——整段落到首键
// 的值上，其余键缺失（文档与命令注释均按重复开关形态给出示例）。
func TestParseCMDArgs(t *testing.T) {
	// 重复开关：逐条解析
	repeated := parseCMDArgs([]string{"target:listeners", "page:1", "size:20"})
	assert.Equal(t, map[string]string{"target": "listeners", "page": "1", "size": "20"}, repeated)

	// 逗号拼接：不拆分，整段成为首键的值
	commaJoined := parseCMDArgs([]string{"target:listeners,page:1,size:20"})
	assert.Equal(t, map[string]string{"target": "listeners,page:1,size:20"}, commaJoined)
	_, hasPage := commaJoined["page"]
	assert.False(t, hasPage, "逗号拼接不应拆出后续键")

	// 值内含冒号：只按首个冒号切分（任务名含冒号）
	assert.Equal(t, map[string]string{"name": "example.simple", "key": "a:b"},
		parseCMDArgs([]string{"name:example.simple", "key:a:b"}))

	// 无冒号或冒号在首位：丢弃
	assert.Empty(t, parseCMDArgs([]string{"novalue", ":x", ""}))
	assert.Empty(t, parseCMDArgs(nil))

	// 同键重复：后者覆盖前者
	assert.Equal(t, map[string]string{"id": "12"}, parseCMDArgs([]string{"id:8", "id:12"}))
}
