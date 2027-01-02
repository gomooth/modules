// fanout_test.go 验证远端扇出 handler：Ship 开启时 New 返回的 logger 双写
// 本地文件与包级 ship 槽（槽可晚挂载——挂载前的派生操作在新挂载者上按序
// 重放）；Enabled 取本地/远端并集，Handle 聚合两端错误；Ship 未开不扇出，
// 摘除（nil）即断远端、本地照常落盘。
package logger_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/logger"
)

// errBoom fake 远端的 Handle 注入错误。
var errBoom = errors.New("boom: remote write failed")

// fakeRemote 假远端 slog.Handler：登记派生操作序列（WithAttrs/WithGroup）
// 与 Handle 收到的记录；enabledFn 为级别门（缺省全放行），err 非 nil 时
// Handle 原样返回。派生方法共享同一实例（fake 只记录序列，不做真派生）。
type fakeRemote struct {
	mu        sync.Mutex
	enabledFn func(slog.Level) bool
	err       error
	ops       []string
	recs      []slog.Record
}

func newFakeRemote() *fakeRemote {
	return &fakeRemote{enabledFn: func(slog.Level) bool { return true }}
}

func (f *fakeRemote) Enabled(_ context.Context, l slog.Level) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enabledFn(l)
}

func (f *fakeRemote) Handle(_ context.Context, r slog.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recs = append(f.recs, r)
	f.ops = append(f.ops, "handle("+r.Message+")")
	return f.err
}

func (f *fakeRemote) WithAttrs(attrs []slog.Attr) slog.Handler {
	f.mu.Lock()
	defer f.mu.Unlock()
	parts := make([]string, 0, len(attrs))
	for _, a := range attrs {
		parts = append(parts, a.Key+"="+a.Value.String())
	}
	f.ops = append(f.ops, "attrs("+strings.Join(parts, ",")+")")
	return f
}

func (f *fakeRemote) WithGroup(name string) slog.Handler {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "group("+name+")")
	return f
}

// records 返回已收记录的快照。
func (f *fakeRemote) records() []slog.Record {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]slog.Record(nil), f.recs...)
}

// opSequence 返回派生/Handle 操作序列快照。
func (f *fakeRemote) opSequence() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.ops...)
}

// disableAll 全禁级别门（Enabled 恒 false）。
func (f *fakeRemote) disableAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enabledFn = func(slog.Level) bool { return false }
}

// probeFiles 候选日志文件路径：lumberjack 按启动日期建名，跨午夜窗口下
// 写前（d0）与写后两个日期文件都作候选（写后取名会错过探针实际落盘的
// 「昨日」文件；format_test.go 的 writeProbe 同款口径）。
func probeFiles(dir, category string, d0 time.Time) []string {
	files := []string{filepath.Join(dir, category, d0.Format("2006-01-02")+".log")}
	if now := time.Now().Format("2006-01-02"); now != d0.Format("2006-01-02") {
		files = append(files, filepath.Join(dir, category, now+".log"))
	}
	return files
}

// allLines 读全部存在候选文件的行（缺文件跳过——负断言时本地可能一行未落）。
func allLines(files []string) []string {
	var lines []string
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		lines = append(lines, strings.Split(string(data), "\n")...)
	}
	return lines
}

// TestNewShipDisabledHasNoFanout Ship 未开：New 返回纯本地 logger，
// 槽上挂了假远端也零转发（扇出只随 Ship.Enabled 装配）。
func TestNewShipDisabledHasNoFanout(t *testing.T) {
	t.Cleanup(func() { logger.SetShipHandler(nil) })

	dir := t.TempDir()
	fake := newFakeRemote()
	d0 := time.Now()

	l := logger.New(logger.LogConfig{Dir: dir, Level: "debug"}, "ship-off")
	require.NotNil(t, l)

	logger.SetShipHandler(fake)
	l.Info("off-probe")

	assert.Empty(t, fake.records(), "Ship 未开时远端不应收到任何记录")
	findProbeLine(t, probeFiles(dir, "ship-off", d0), "off-probe")
}

// TestFanoutForwardsToRemoteAttachedLate 晚挂载主路径：挂载前只落本地
// （远端零收到）；SetShipHandler 后同一条 logger 的新记录双写。
func TestFanoutForwardsToRemoteAttachedLate(t *testing.T) {
	t.Cleanup(func() { logger.SetShipHandler(nil) })

	dir := t.TempDir()
	fake := newFakeRemote()
	d0 := time.Now()

	l := logger.New(logger.LogConfig{
		Dir:   dir,
		Level: "debug",
		Ship:  logger.LogShipConfig{Enabled: true},
	}, "ship-late")
	require.NotNil(t, l)

	l.Info("early-a")
	assert.Empty(t, fake.records(), "挂载前远端不收到（槽空）")
	findProbeLine(t, probeFiles(dir, "ship-late", d0), "early-a")

	logger.SetShipHandler(fake)
	l.Info("mid-m")

	recs := fake.records()
	require.Len(t, recs, 1, "挂载后远端应恰收到一条")
	assert.Equal(t, "mid-m", recs[0].Message)
	findProbeLine(t, probeFiles(dir, "ship-late", d0), "mid-m")
}

// TestFanoutDerivedBeforeAttachCarriesAttrsAndGroups 挂载前的派生
// （WithAttrs/WithGroup）在挂载后仍生效：远端按序重放操作序列，本地
// 派生照常携带。
func TestFanoutDerivedBeforeAttachCarriesAttrsAndGroups(t *testing.T) {
	t.Cleanup(func() { logger.SetShipHandler(nil) })

	dir := t.TempDir()
	fake := newFakeRemote()
	d0 := time.Now()

	l := logger.New(logger.LogConfig{
		Dir:   dir,
		Level: "debug",
		Ship:  logger.LogShipConfig{Enabled: true},
	}, "ship-derived-before")
	derived := l.With("k", "v").WithGroup("g")

	logger.SetShipHandler(fake)
	derived.Info("derived-before-m", "x", 1)

	assert.Equal(t,
		[]string{"attrs(k=v)", "group(g)", "handle(derived-before-m)"},
		fake.opSequence(),
		"挂载前的派生操作应在远端按序重放")
	recs := fake.records()
	require.Len(t, recs, 1)
	attrs := map[string]slog.Value{}
	recs[0].Attrs(func(a slog.Attr) bool { attrs[a.Key] = a.Value; return true })
	assert.Equal(t, slog.Int64Value(1), attrs["x"], "记录属性应随转发携带")
	findProbeLine(t, probeFiles(dir, "ship-derived-before", d0), "derived-before-m")
}

// TestFanoutDerivedAfterAttachCarriesAttrsAndGroups 挂载后派生：语义与
// 挂载前派生一致（远端重放 + 本地携带）。
func TestFanoutDerivedAfterAttachCarriesAttrsAndGroups(t *testing.T) {
	t.Cleanup(func() { logger.SetShipHandler(nil) })

	dir := t.TempDir()
	fake := newFakeRemote()
	d0 := time.Now()

	l := logger.New(logger.LogConfig{
		Dir:   dir,
		Level: "debug",
		Ship:  logger.LogShipConfig{Enabled: true},
	}, "ship-derived-after")
	logger.SetShipHandler(fake)
	derived := l.With("k", "v").WithGroup("g")
	derived.Info("derived-after-m", "x", 1)

	assert.Equal(t,
		[]string{"attrs(k=v)", "group(g)", "handle(derived-after-m)"},
		fake.opSequence(),
		"挂载后的派生操作应在远端按序重放")
	recs := fake.records()
	require.Len(t, recs, 1)
	attrs := map[string]slog.Value{}
	recs[0].Attrs(func(a slog.Attr) bool { attrs[a.Key] = a.Value; return true })
	assert.Equal(t, slog.Int64Value(1), attrs["x"], "记录属性应随转发携带")
	findProbeLine(t, probeFiles(dir, "ship-derived-after", d0), "derived-after-m")
}

// TestSetShipHandlerNilDetaches 摘除（nil）即断远端：后续记录远端零收到，
// 本地照常落盘。
func TestSetShipHandlerNilDetaches(t *testing.T) {
	t.Cleanup(func() { logger.SetShipHandler(nil) })

	dir := t.TempDir()
	fake := newFakeRemote()
	d0 := time.Now()

	l := logger.New(logger.LogConfig{
		Dir:   dir,
		Level: "debug",
		Ship:  logger.LogShipConfig{Enabled: true},
	}, "ship-detach")
	logger.SetShipHandler(fake)
	l.Info("pre-n")
	require.Len(t, fake.records(), 1)

	logger.SetShipHandler(nil)
	l.Info("post-n")

	assert.Len(t, fake.records(), 1, "摘除后远端不应再收到")
	findProbeLine(t, probeFiles(dir, "ship-detach", d0), "post-n")
}

// TestFanoutEnabledJoinsLocalOrRemote Enabled 取本地/远端并集：本地 info
// 关、远端开 → Debug 启用且记录只进远端不落本地；远端全禁 → 回落本地门
// （Debug 禁、Info 仍启用）。
func TestFanoutEnabledJoinsLocalOrRemote(t *testing.T) {
	t.Cleanup(func() { logger.SetShipHandler(nil) })

	dir := t.TempDir()
	fake := newFakeRemote()
	ctx := context.Background()
	d0 := time.Now()
	probe := fmt.Sprintf("debug-probe-%d", time.Now().UnixNano())

	l := logger.New(logger.LogConfig{
		Dir:   dir,
		Level: "info",
		Ship:  logger.LogShipConfig{Enabled: true},
	}, "ship-enabled")
	logger.SetShipHandler(fake)

	assert.True(t, l.Enabled(ctx, slog.LevelDebug), "本地关、远端开：Debug 应启用")
	l.Debug(probe)
	require.Len(t, fake.records(), 1, "远端开时 Debug 记录应转发远端")

	// 先证本地文件确实在写（Info 达本地门、必落盘）——否则下面的负断言
	// 空转（缺文件的 allLines 恒零命中）
	infoProbe := fmt.Sprintf("info-probe-%d", time.Now().UnixNano())
	l.Info(infoProbe)
	findProbeLine(t, probeFiles(dir, "ship-enabled", d0), infoProbe)

	for _, line := range allLines(probeFiles(dir, "ship-enabled", d0)) {
		assert.NotContains(t, line, probe, "本地级别未达：Debug 不应落本地文件")
	}

	fake.disableAll()
	assert.False(t, l.Enabled(ctx, slog.LevelDebug), "远端全禁后 Debug 应禁用")
	assert.True(t, l.Enabled(ctx, slog.LevelInfo), "本地 info 级别不受远端影响")
}

// TestFanoutHandleJoinsErrors 两端错误聚合：远端 Handle 报错经扇出上抛
// （errors.Is 可判），本地落盘不受影响。
func TestFanoutHandleJoinsErrors(t *testing.T) {
	t.Cleanup(func() { logger.SetShipHandler(nil) })

	dir := t.TempDir()
	fake := newFakeRemote()
	fake.err = errBoom
	d0 := time.Now()

	l := logger.New(logger.LogConfig{
		Dir:   dir,
		Level: "debug",
		Ship:  logger.LogShipConfig{Enabled: true},
	}, "ship-err")
	logger.SetShipHandler(fake)

	r := slog.NewRecord(time.Now(), slog.LevelInfo, "err-probe", 0)
	err := l.Handler().Handle(context.Background(), r)
	require.Error(t, err, "远端 Handle 报错应上抛")
	assert.ErrorIs(t, err, errBoom, "扇出应聚合远端错误")
	findProbeLine(t, probeFiles(dir, "ship-err", d0), "err-probe")
}

// TestFanoutConcurrentAttachDetach 并发挂载/摘除下持续写日志：无 panic、
// 无 race（-race 门下跑），日志器本身不因槽的原子换装出错。
func TestFanoutConcurrentAttachDetach(t *testing.T) {
	t.Cleanup(func() { logger.SetShipHandler(nil) })

	dir := t.TempDir()
	fake := newFakeRemote()

	l := logger.New(logger.LogConfig{
		Dir:   dir,
		Level: "debug",
		Ship:  logger.LogShipConfig{Enabled: true},
	}, "ship-concurrent")
	logger.SetShipHandler(fake)

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			logger.SetShipHandler(fake)
			logger.SetShipHandler(nil)
		}
	}()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				l.Info(fmt.Sprintf("c-%d-%d", n, j))
			}
		}(i)
	}
	wg.Wait()
	close(stop)
	<-done
}
