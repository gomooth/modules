package queuer

// 任务重放闭环测试：重放走包装链（失败落库/轮次 span）+ 与定时调度同键
// 互斥（fail-loud）——曾经裸跑绕过锁与闭环的回归护栏。

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/gomooth/locker"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/internal/store/failedstore"
)

// heldLocker 恒被占的锁桩（模拟他实例持锁——redislock 同实例本地重入，
// 跨实例互斥语义归家族仓，此处只注入「Lock 失败」分支）。
type heldLocker struct{}

func (heldLocker) Lock(ctx context.Context, key string) error    { return assert.AnError }
func (heldLocker) TryLock(ctx context.Context, key string) error { return assert.AnError }
func (heldLocker) UnLock(ctx context.Context, key string) error  { return nil }
func (heldLocker) Close() error                                  { return nil }
func (heldLocker) Wait() error                                   { return nil }

var _ locker.ILocker = heldLocker{}

// TestReplayJobFailureSavedToFailedJobs 重放失败必须落 failed_jobs
// （闭环自愈：重放失败不落库=失败记录链路自断，毒任务永远无法补偿）。
func TestReplayJobFailureSavedToFailedJobs(t *testing.T) {
	if !config.Current().Data.Locker.Enabled {
		t.Skip("locker 未启用（sqlite 开箱形态）——replay 需分布式锁")
	}
	t.Cleanup(registry.ResetForTest)
	ctx := context.Background()

	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(failedstore.MigrateModels()...))
	jobName := "fl-replay-fail-job"
	t.Cleanup(func() { _ = db.Exec("DELETE FROM failed_jobs WHERE job_name = ?", jobName).Error })

	registry.RegisterJob(registry.Job{
		Name: jobName,
		Spec: "* * * * *",
		Run: func(ctx context.Context) error {
			return assert.AnError
		},
	})

	require.Error(t, runReplay(ctx, map[string]string{"target": "jobs", "name": jobName}),
		"重放失败 job 应返回错误")

	var count int64
	require.NoError(t, db.Raw("SELECT COUNT(*) FROM failed_jobs WHERE job_name = ?", jobName).Scan(&count).Error)
	assert.Positive(t, count, "重放失败应落 failed_jobs（失败闭环回正）")
}

// TestReplayJobLockHeldReturnsError 锁占用（与定时调度同键 jobTask:<name>）
// 时重放必须 fail-loud 返回错误——手动操作者须知没跑成，不得静默跳过
// 或与调度器并发双跑。
func TestReplayJobLockHeldReturnsError(t *testing.T) {
	t.Cleanup(registry.ResetForTest)
	ctx := context.Background()

	saved := replayLockerFn
	replayLockerFn = func() (locker.ILocker, error) { return heldLocker{}, nil }
	t.Cleanup(func() { replayLockerFn = saved })

	jobName := "fl-replay-locked-job"
	var fired atomic.Int32
	registry.RegisterJob(registry.Job{
		Name: jobName,
		Spec: "* * * * *",
		Run:  func(ctx context.Context) error { fired.Add(1); return nil },
	})

	err := runReplay(ctx, map[string]string{"target": "jobs", "name": jobName})
	require.Error(t, err, "锁占用（调度器在跑同名任务）时重放应拒绝")
	assert.Contains(t, err.Error(), "running", "拒绝理由应指明任务在运行")
	assert.Zero(t, fired.Load(), "锁占用时任务不得被执行")
}

// TestReplayJobPanicSavedToFailedJobs 重放毒任务 panic 的失败落库
// （panic 路径 pkg 包装链的 failedSaver 不可达——recover 抢先；本地补
// 落库：失败闭环在 panic 类上同样闭合，命令非零退出）。
func TestReplayJobPanicSavedToFailedJobs(t *testing.T) {
	if !config.Current().Data.Locker.Enabled {
		t.Skip("locker 未启用（sqlite 开箱形态）——replay 需分布式锁")
	}
	t.Cleanup(registry.ResetForTest)
	ctx := context.Background()

	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(failedstore.MigrateModels()...))
	jobName := "fl-replay-panic-job"
	t.Cleanup(func() { _ = db.Exec("DELETE FROM failed_jobs WHERE job_name = ?", jobName).Error })

	registry.RegisterJob(registry.Job{
		Name: jobName,
		Spec: "* * * * *",
		Run: func(ctx context.Context) error {
			panic("poison job boom")
		},
	})

	require.Error(t, runReplay(ctx, map[string]string{"target": "jobs", "name": jobName}),
		"panic 的重放应转化为错误返回（非静默成功）")

	var count int64
	require.NoError(t, db.Raw("SELECT COUNT(*) FROM failed_jobs WHERE job_name = ?", jobName).Scan(&count).Error)
	assert.Positive(t, count, "panic 失败应落 failed_jobs（闭环在 panic 类上闭合）")
}
