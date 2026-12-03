package crontab

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"

	"github.com/gomooth/pkg/job"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 本文件为纯单测：用例全用 fake tryLock（包级注入缝替换 + t.Cleanup 复位），
// 不触碰真实 Redis/DB（默认档纪律）。执行指标已归 pkg（job.run.total），
// 此处只锚定锁语义。

// fakeSeams 替换包级注入缝 tryLock 并登记复位（全局态纪律）。
func fakeSeams(t *testing.T, lock tryLockFunc) {
	t.Helper()

	savedTry := tryLock
	tryLock = lock
	t.Cleanup(func() { tryLock = savedTry })
}

// fakeCronJob 记录执行次数的假 inner（cron.Job）。
type fakeCronJob struct {
	calls int
}

func (f *fakeCronJob) Run() {
	f.calls++
}

// TestLockedJobRunsAndReleases 拿到锁：inner 执行一次、release 被调。
func TestLockedJobRunsAndReleases(t *testing.T) {
	var released int
	fakeSeams(t, func(name string) (func(), bool, error) {
		assert.Equal(t, "unit.locked-job", name, "tryLock 应收到任务名")
		return func() { released++ }, true, nil
	})

	s := New(context.Background()).(*server)
	inner := &fakeCronJob{}

	j := s.decorate("unit.locked-job", inner)
	require.NotNil(t, j)
	j.Run()

	assert.Equal(t, 1, inner.calls, "拿到锁后 inner 应执行一次")
	assert.Equal(t, 1, released, "执行完成后 release 应被调用")
}

// TestLockedJobSkipsWhenHeld 锁被他持（ok=false, err=nil）：inner 不执行、
// 无 release——外层位置保证跳过轮不进 pkg 执行链。
func TestLockedJobSkipsWhenHeld(t *testing.T) {
	var released int
	fakeSeams(t, func(string) (func(), bool, error) {
		return func() { released++ }, false, nil
	})

	s := New(context.Background()).(*server)
	inner := &fakeCronJob{}

	s.decorate("unit.held-job", inner).Run()

	assert.Zero(t, inner.calls, "锁被他持时 inner 不应执行")
	assert.Zero(t, released, "未拿到锁不应调用 release")
}

// TestLockedJobRunsWhenLockerUnavailable locker 不可用（err 分支）：
// inner 照跑（无锁）。
func TestLockedJobRunsWhenLockerUnavailable(t *testing.T) {
	fakeSeams(t, func(string) (func(), bool, error) {
		return nil, false, errors.New("locker is disabled")
	})

	s := New(context.Background()).(*server)
	inner := &fakeCronJob{}

	s.decorate("unit.nolock-job", inner).Run()

	assert.Equal(t, 1, inner.calls, "locker 不可用时应无锁照跑")
}

// TestLockedJobPanicStillReleases panic 轮 release 仍被调（defer 语义），
// 且任务体 panic 在适配层转为错误进入包装链的失败登记。
func TestLockedJobPanicStillReleases(t *testing.T) {
	const name = "unit.panic-job"
	t.Cleanup(func() {
		runningRounds.Delete(name)
		lockSkipCounts.Delete("jobTask:" + name)
	})

	var released int
	fakeSeams(t, func(string) (func(), bool, error) {
		return func() { released++ }, true, nil
	})

	var buf bytes.Buffer
	testLog := slog.New(slog.NewTextHandler(&buf, nil))

	var savedErr error
	wrapper := job.NewCronJobWrapper(
		job.WrapWithLogger(testLog),
		job.WrapWithFailedSaver(func(_ context.Context, _ string, _ []string, err error) {
			savedErr = err
		}),
	)
	inner := wrapper.FromCommandJob(context.Background(), name, funcJob{
		name: name,
		run:  func(context.Context) error { panic("unit: job panic") },
		log:  testLog,
	})

	s := New(context.Background()).(*server)
	require.NotPanics(t, func() { s.decorate(name, inner).Run() })

	assert.Equal(t, 1, released, "panic 轮 release 仍应调用（defer 语义）")
	require.Error(t, savedErr, "任务体 panic 应转为错误并进入失败登记")
	assert.Contains(t, savedErr.Error(), "unit: job panic")
}

// TestLockSkipWarnThrottle 锁占告警限频节奏（audit drops 同款）：首条即报、
// 2–256 静默、257 再报；key 维度互不干扰。
func TestLockSkipWarnThrottle(t *testing.T) {
	// sync.Map 含 noCopy 不可值拷贝重置——改为清理本用例污染的 key
	//（全局态纪律：恢复原状态）。
	t.Cleanup(func() {
		lockSkipCounts.Delete("jobTask:unit.a")
		lockSkipCounts.Delete("jobTask:unit.b")
	})

	w1, _ := lockSkipWarn("jobTask:unit.a")
	assert.True(t, w1, "首条应告警")
	for i := int64(2); i <= 256; i++ {
		w, _ := lockSkipWarn("jobTask:unit.a")
		assert.False(t, w, "第 %d 条应静默", i)
	}
	w, count := lockSkipWarn("jobTask:unit.a")
	assert.True(t, w, "第 257 条应再告警")
	assert.Equal(t, int64(257), count)

	wB, _ := lockSkipWarn("jobTask:unit.b")
	assert.True(t, wB, "不同 key 独立计数首条告警")
}

// gateCronJob 带钩子的假 inner：用于控制轮次进入与阻塞退出时机。
type gateCronJob struct {
	calls int
	onRun func()
}

func (g *gateCronJob) Run() {
	g.calls++
	if g.onRun != nil {
		g.onRun()
	}
}

// TestLockedJobSkipsOverlappingRound 同进程内上一轮未结束时，下一轮在取分布式
// 锁之前即被拦截跳过，并走同一限频告警通道；上一轮结束后下一轮恢复正常执行。
func TestLockedJobSkipsOverlappingRound(t *testing.T) {
	const name = "unit.overlap-job"
	t.Cleanup(func() {
		runningRounds.Delete(name)
		lockSkipCounts.Delete("jobTask:" + name)
	})

	var logBuf bytes.Buffer
	savedLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(savedLogger) })

	var lockCalls atomic.Int64
	fakeSeams(t, func(string) (func(), bool, error) {
		lockCalls.Add(1)
		return func() {}, true, nil
	})

	s := New(context.Background()).(*server)
	entered := make(chan struct{})
	finish := make(chan struct{})
	done := make(chan struct{})

	first := &gateCronJob{
		onRun: func() {
			close(entered)
			<-finish
		},
	}
	go func() {
		defer close(done)
		s.decorate(name, first).Run()
	}()

	<-entered
	before := lockCalls.Load()

	second := &gateCronJob{}
	s.decorate(name, second).Run()

	assert.Equal(t, int64(0), lockCalls.Load()-before, "同任务上一轮未结束时不得取分布式锁")
	assert.Zero(t, second.calls, "同任务上一轮未结束时本轮 inner 不应执行")

	var skipped int64
	if v, ok := lockSkipCounts.Load("jobTask:" + name); ok {
		skipped = v.(*atomic.Int64).Load()
	}
	assert.Equal(t, int64(1), skipped, "同进程重叠跳过应与锁占跳过走同一告警通道（同键计数）")
	assert.Contains(t, logBuf.String(), "previous round still running", "同进程重叠跳过应输出告警文案")

	close(finish)
	<-done

	third := &gateCronJob{}
	s.decorate(name, third).Run()

	assert.Equal(t, 1, third.calls, "上一轮结束后下一轮应正常执行")
	assert.Equal(t, int64(2), lockCalls.Load(), "放行的两轮各取一次分布式锁")
}
