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
	"server-api/testhelper"
)

// passthroughLocker 全放行的锁桩（测试注入：隔离分布式锁，只验证重放逻辑）。
type passthroughLocker struct{}

func (passthroughLocker) Lock(ctx context.Context, key string) error    { return nil }
func (passthroughLocker) TryLock(ctx context.Context, key string) error { return nil }
func (passthroughLocker) UnLock(ctx context.Context, key string) error  { return nil }
func (passthroughLocker) Close() error                                  { return nil }
func (passthroughLocker) Wait() error                                   { return nil }

var _ locker.ILocker = passthroughLocker{}

// keyedHeldLocker 只拒绝指定键的锁桩（模拟他实例持有特定键——同实例本地重入，
// 跨实例互斥语义归 locker 仓，此处只注入指定键的 Lock 失败分支）。
type keyedHeldLocker struct {
	held string
}

func (l keyedHeldLocker) Lock(ctx context.Context, key string) error {
	if key == l.held {
		return assert.AnError
	}
	return nil
}

func (l keyedHeldLocker) TryLock(ctx context.Context, key string) error {
	if key == l.held {
		return assert.AnError
	}
	return nil
}

func (keyedHeldLocker) UnLock(ctx context.Context, key string) error { return nil }
func (keyedHeldLocker) Close() error                                 { return nil }
func (keyedHeldLocker) Wait() error                                  { return nil }

var _ locker.ILocker = keyedHeldLocker{}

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
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))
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
	replayLockerFn = func() (locker.ILocker, error) { return keyedHeldLocker{held: "jobTask:fl-replay-locked-job"}, nil }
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
	assert.Contains(t, err.Error(), "jobTask:fl-replay-locked-job", "拒绝理由应点名被占用的锁键")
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
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))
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
	assert.Equal(t, int64(1), count, "panic 重放应恰好落一条失败记录（适配层转错误后由包装链登记一次）")
}

// TestReplayCommandLockHeldReturnsError 重放命令级互斥锁被占用时必须显式报错，
// 不得静默返回成功或执行重放。
func TestReplayCommandLockHeldReturnsError(t *testing.T) {
	t.Cleanup(registry.ResetForTest)
	ctx := context.Background()

	saved := replayLockerFn
	replayLockerFn = func() (locker.ILocker, error) { return keyedHeldLocker{held: "jobTask:failed:replay"}, nil }
	t.Cleanup(func() { replayLockerFn = saved })

	var fired atomic.Int32
	registry.RegisterJob(registry.Job{
		Name: "fl-replay-busy-job",
		Spec: "* * * * *",
		Run:  func(ctx context.Context) error { fired.Add(1); return nil },
	})

	err := runReplay(ctx, map[string]string{"target": "jobs", "name": "fl-replay-busy-job"})
	require.Error(t, err, "重放锁被占用应报错而非静默成功")
	assert.Contains(t, err.Error(), "jobTask:failed:replay")
	assert.Zero(t, fired.Load(), "锁被占用时不得执行重放")
}
