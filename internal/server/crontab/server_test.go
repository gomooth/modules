package crontab

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	gormsqlite "github.com/gomooth/framework/dbutil/sqlite"
	pkgtelemetry "github.com/gomooth/framework/telemetry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	otellog "go.opentelemetry.io/otel/log"
	otelmetric "go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"gorm.io/gorm"

	"server-api/internal/config"
	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/internal/store/failedstore"
	"server-api/internal/telemetry"
	"server-api/testhelper"
)

// TestMain 统一初始化测试环境（失败落库需 platform DB）。
func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestFailedSaverForBindsJobName jobName 前置修复：
// failedSaverFor(name) 闭包覆盖 pkg %T 常量缺陷——failed_jobs 落库 JobName
// 为绑定的真名而非 "crontab.funcJob"。
func TestFailedSaverForBindsJobName(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	// 测试路径不自跑注册迁移链——本用例所需表自建（先例 :TestFailedSaverPersistsUnderJobSpan）
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))

	s := New(context.Background()).(*server)
	fn := s.failedSaverFor("test.fail-job")
	require.NotNil(t, fn)

	// pkg wrapper 以 %T 传入的常量名应被闭包覆盖
	fn(context.Background(), "crontab.funcJob", nil, errors.New("boom"))

	var jobName string
	require.NoError(t, db.Table("failed_jobs").Select("job_name").Order("id DESC").Limit(1).Scan(&jobName).Error)
	assert.Equal(t, "test.fail-job", jobName, "落库应为闭包绑定的任务名而非 %T 常量")

	// 测试数据自清理
	db.Exec("DELETE FROM failed_jobs WHERE job_name = ?", "test.fail-job")
}

// TestFailedSaverPersistsUnderJobSpan 失败落库 db span 挂轮次链路（插件级重写：
// sqlite 内存库直挂 gormPlugin——原全局库形态受 TestMain 环境约束受阻，
// 改为锚定插件 span 父子语义本身，failedSaver 落库面由 JobName 测试覆盖）。
func TestFailedSaverPersistsUnderJobSpan(t *testing.T) {
	recorder := setupRecorder(t)

	// Trace 开（采样 1.0——缺省 0 全丢的坑）后取插件
	savedTrace := config.Current().App.Trace
	config.Current().App.Trace = config.Trace{Enabled: true, DbSpan: true, SampleRatio: 1.0}
	t.Cleanup(func() { config.Current().App.Trace = savedTrace })

	plugin := telemetry.GormPlugin()
	require.NotNil(t, plugin, "Trace+DbSpan 开启时应产出插件")

	db, err := gorm.Open(gormsqlite.Open(filepath.Join(t.TempDir(), "span.db")), &gorm.Config{Plugins: map[string]gorm.Plugin{plugin.Name(): plugin}})
	require.NoError(t, err)
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))

	// 轮次 span 的 ctx 下执行 create——db create span 应以轮次 span 为父
	ctx, round := pkgtelemetry.Tracer("job").Start(context.Background(), "fake-round")
	defer round.End()

	require.NoError(t, failedstore.SaveJobFailure(ctx, db, failedstore.JobFailure{
		Name: "span-job", Errors: "boom",
	}))
	t.Cleanup(func() { _ = db.Exec("DELETE FROM failed_jobs WHERE job_name = ?", "span-job").Error })

	var found bool
	var dbSpan sdktrace.ReadOnlySpan
	for _, sp := range recorder.Ended() {
		if sp.Name() == "db create" {
			found, dbSpan = true, sp
		}
	}
	require.True(t, found, "应存在 db create span")
	assert.Equal(t, round.SpanContext().SpanID(), dbSpan.Parent().SpanID(),
		"落库 db span 的父应为轮次 span")
}

// TestFailedSaverPersistsUnderCancelledCtx 轮次超时/停机取消（v0.4.0：回调
// 收到的轮次 ctx 可能已 deadline/cancelled）：失败记录仍必须落库——
// failedSaver 内 WithoutCancel 兜底（失败记录恰在此路径最需留痕）。
func TestFailedSaverPersistsUnderCancelledCtx(t *testing.T) {

	// 同进程 InitDataBase 只成功一次（dbmanager 全局注册幂等限制）：
	// 首用例已初始化时复用全局连接，仅容忍 duplicate registration
	if err := global.InitDataBase(); err != nil {
		if !errors.Is(err, database.ErrDuplicateRegistration) {
			t.Fatalf("InitDataBase 失败: %v", err)
		}
	}

	db, err := global.Database().Get("platform")
	require.NoError(t, err, "platform 连接应可用")
	// 测试路径不自跑注册迁移链——本用例所需表自建（先例 :TestFailedSaverPersistsUnderJobSpan）
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))
	cleanFailedJobs := func() {
		_ = db.Exec("DELETE FROM failed_jobs WHERE job_name = ?", "job-cancelled").Error
	}
	cleanFailedJobs()
	t.Cleanup(cleanFailedJobs)

	// 模拟 pkg job v0.4.0 超时轮次：deadline 已过的 ctx 传给回调
	tctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	// 轮询等 deadline 触发（固定 sleep 在并行满载下会因 timer 触发延迟
	// 偶发假红——余量形态不依赖调度时运）
	require.Eventually(t, func() bool { return tctx.Err() != nil },
		time.Second, time.Millisecond, "前置：模拟 ctx 应已超时")

	s := server{}
	s.failedSaver(tctx, "job-cancelled", nil, errors.New("timeout boom"))

	var count int64
	require.NoError(t, db.Table("failed_jobs").Where("job_name = ?", "job-cancelled").Count(&count).Error)
	assert.Equal(t, int64(1), count, "已取消 ctx 下失败记录仍应落库")
}

// recorderProvider pkgtelemetry.Provider 测试替身（SpanRecorder 直挂 pkg
// 全局；形态沿 internal/telemetry/plugins_test.go 先例）。
type recorderProvider struct {
	tp trace.TracerProvider
}

var _ pkgtelemetry.Provider = (*recorderProvider)(nil)

func (p *recorderProvider) TracerProvider() trace.TracerProvider { return p.tp }
func (p *recorderProvider) MeterProvider() otelmetric.MeterProvider {
	return metricnoop.NewMeterProvider()
}
func (p *recorderProvider) LoggerProvider() otellog.LoggerProvider { return nil }
func (p *recorderProvider) Shutdown(context.Context) error         { return nil }

// setupRecorder 装配断言用全局态并复位（t.Cleanup，纪律沿 plugins_test.go）。
func setupRecorder(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()

	recorder := tracetest.NewSpanRecorder()
	pkgtelemetry.SetProvider(&recorderProvider{
		tp: sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)),
	})
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(telemetry.Reset)

	return recorder
}

// TestFailedSaverSpanThroughGlobalDB failedSaver 生产链路（闭包→
// WithoutCancel→全局库落库）的 db span 挂轮次——重建全局库挂 DbSpan 插件
// （TestMain 默认 trace off 建库，插件未挂是此前受阻真因）。
func TestFailedSaverSpanThroughGlobalDB(t *testing.T) {
	recorder := setupRecorder(t)

	savedTrace := config.Current().App.Trace
	config.Current().App.Trace = config.Trace{Enabled: true, DbSpan: true, SampleRatio: 1.0}
	// dbutil 连接 holder 按 DSN 缓存：必须先 CloseAll 清缓存，否则重建
	// 「命中」TestMain 建的无插件旧连接（此前受阻病因链）
	_ = database.CloseAll() // 关连接+清注册+清 holder 缓存
	if err := global.InitDataBase(); err != nil {
		t.Fatalf("InitDataBase 失败: %v", err)
	}

	t.Cleanup(func() {
		config.Current().App.Trace = savedTrace
		_ = database.CloseAll()
		_ = global.InitDataBase()
	})

	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	// 测试路径不自跑注册迁移链——本用例所需表自建（先例 :TestFailedSaverPersistsUnderJobSpan）
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))

	ctx, round := pkgtelemetry.Tracer("job").Start(context.Background(), "fake-round-span")
	defer round.End()

	s := New(context.Background()).(*server)
	s.failedSaverFor("span-global-job")(ctx, "crontab.funcJob", nil, errors.New("boom"))

	t.Cleanup(func() { _ = db.Exec("DELETE FROM failed_jobs WHERE job_name = ?", "span-global-job").Error })

	var count int64
	require.NoError(t, db.Table("failed_jobs").Where("job_name = ?", "span-global-job").Count(&count).Error)
	assert.Equal(t, int64(1), count, "失败记录应落库")

	var found bool
	var dbSpan sdktrace.ReadOnlySpan
	for _, sp := range recorder.Ended() {
		if sp.Name() == "db create" {
			found, dbSpan = true, sp
		}
	}
	require.True(t, found, "全局库应产出 db create span（插件已挂）")
	assert.Equal(t, round.SpanContext().SpanID(), dbSpan.Parent().SpanID(), "生产链路 db span 的父应为轮次 span")
}

// TestCrontabBadSpecFailsFast 非法 cron 表达式在启动期报错（批处理不
// 得静默缺失：任务注册失败只记日志后照常起，运行态看似正常而任务永不
// 执行——与「批任务不得假成功」哲学反向）。
func TestCrontabBadSpecFailsFast(t *testing.T) {
	t.Cleanup(registry.ResetForTest)

	registry.RegisterJob(registry.Job{
		Name: "bad.spec",
		Spec: "not-a-cron",
		Run:  func(ctx context.Context) error { return nil },
	})

	err := New(context.Background()).Start(context.Background())
	assert.Error(t, err, "非法表达式应使 Start 返回错误")
	assert.Contains(t, err.Error(), "bad.spec", "错误应携带任务名便于定位")
}
