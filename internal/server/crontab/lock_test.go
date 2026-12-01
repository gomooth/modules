package crontab

import (
	"context"
	"errors"
	"testing"

	"github.com/gomooth/pkg/job"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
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

// TestLockedJobPanicStillReleases panic 轮 release 仍被调（defer 语义）。
// panic 归因与执行指标已归 pkg（job.run.total{result=panic}），此处只锚定
// 锁语义：按 register() 同款两选项构造 pkg 链（FailedSaver 在 panic 路径
// 不触发、不碰 DB），inner panic 被 pkg recover 兜住后 defer release 照常
// 执行。
func TestLockedJobPanicStillReleases(t *testing.T) {
	var released int
	fakeSeams(t, func(string) (func(), bool, error) {
		return func() { released++ }, true, nil
	})

	const name = "unit.panic-job"
	s := New(context.Background()).(*server)

	wrapper := job.NewCronJobWrapper(
		job.WrapWithLogger(global.Log),
		job.WrapWithFailedSaver(s.failedSaverFor(name)),
	)
	inner := wrapper.FromCommandJob(context.Background(), name, funcJob{
		run: func(context.Context) error { panic("unit: job panic") },
	})

	s.decorate(name, inner).Run()

	assert.Equal(t, 1, released, "panic 轮 release 仍应调用（defer 语义）")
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
