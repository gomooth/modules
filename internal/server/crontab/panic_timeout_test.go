package crontab

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/internal/store/failedstore"
	"server-api/testhelper"
)

// silenceGlobalLog 临时将 global.Log 替换为内存缓冲 logger，测试结束复位，
// 避免预期内的 panic/超时 ERROR 日志刷屏测试输出。
func silenceGlobalLog(t *testing.T) {
	t.Helper()

	var buf bytes.Buffer
	prev := global.Log
	global.Log = slog.New(slog.NewTextHandler(&buf, nil))
	t.Cleanup(func() { global.Log = prev })
}

// failedJobsDB 取平台库、确保失败记录表存在，并在测前/测后清理本任务名的行。
func failedJobsDB(t *testing.T, jobName string) *gorm.DB {
	t.Helper()

	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))

	clean := func() {
		_ = db.Exec("DELETE FROM failed_jobs WHERE job_name = ?", jobName).Error
	}
	clean()
	t.Cleanup(clean)
	return db
}

// latestFailedJobReason 返回指定任务最新一条失败记录的 errors 列。
func latestFailedJobReason(t *testing.T, db *gorm.DB, jobName string) string {
	t.Helper()

	var reason string
	err := db.Table("failed_jobs").
		Where("job_name = ?", jobName).
		Order("id DESC").
		Limit(1).
		Select("errors").
		Scan(&reason).Error
	require.NoError(t, err)
	return reason
}

// failedJobsCount 返回指定任务在 failed_jobs 中的记录条数。
func failedJobsCount(t *testing.T, db *gorm.DB, jobName string) int64 {
	t.Helper()

	var count int64
	err := db.Table("failed_jobs").Where("job_name = ?", jobName).Count(&count).Error
	require.NoError(t, err)
	return count
}

// TestJobPanicSavedToFailedJobs 任务体 panic 在适配层转为错误后经包装链
// 登记 failed_jobs，原因列以「panic: 」开头并携带 panic 值。
func TestJobPanicSavedToFailedJobs(t *testing.T) {
	silenceGlobalLog(t)

	const jobName = "unit.panic-saved-job"
	db := failedJobsDB(t, jobName)

	s := New(context.Background()).(*server)
	s.wrap(registry.Job{
		Name: jobName,
		Run: func(context.Context) error {
			panic("unit: job panic")
		},
	}).Run()

	assert.Equal(t, int64(1), failedJobsCount(t, db, jobName), "panic 轮应恰好落一条失败记录")
	reason := latestFailedJobReason(t, db, jobName)
	assert.True(t, strings.HasPrefix(reason, "panic: "), "panic 轮的原因应以「panic: 」开头（实际：%q）", reason)
	assert.Contains(t, reason, "unit: job panic")
	assert.Contains(t, reason, "TestJobPanicSavedToFailedJobs", "落库原因应保留任务体栈帧，不得被列宽截断")
}

// TestJobTimeoutSavedToFailedJobs 单轮任务超时后落 failed_jobs，原因列以「超时：」开头。
func TestJobTimeoutSavedToFailedJobs(t *testing.T) {
	silenceGlobalLog(t)

	const jobName = "unit.timeout-job"
	db := failedJobsDB(t, jobName)

	s := New(context.Background()).(*server)
	start := time.Now()
	s.wrap(registry.Job{
		Name:    jobName,
		Timeout: 50 * time.Millisecond,
		Run: func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}).Run()

	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Equal(t, int64(1), failedJobsCount(t, db, jobName), "超时轮应落一条失败记录")
	reason := latestFailedJobReason(t, db, jobName)
	assert.True(t, strings.HasPrefix(reason, "超时："), "超时轮的原因应以「超时：」开头（实际：%q）", reason)
}

// TestJobTimeoutRecordsEvenIfJobIgnoresCancel 任务体忽略传入的 ctx 取消时，
// 到点仍立即返回并落 failed_jobs（超时保证的是到点落失败记录，而非强杀协程）。
func TestJobTimeoutRecordsEvenIfJobIgnoresCancel(t *testing.T) {
	silenceGlobalLog(t)

	const jobName = "unit.timeout-stuck-job"
	db := failedJobsDB(t, jobName)

	release := make(chan struct{})
	var mu sync.Mutex
	var closed bool
	var wg sync.WaitGroup
	t.Cleanup(func() {
		mu.Lock()
		closed = true
		close(release)
		mu.Unlock()
		wg.Wait()
	})

	s := New(context.Background()).(*server)
	start := time.Now()
	s.wrap(registry.Job{
		Name:    jobName,
		Timeout: 50 * time.Millisecond,
		Run: func(context.Context) error {
			mu.Lock()
			if closed {
				mu.Unlock()
				return nil
			}
			wg.Add(1)
			mu.Unlock()
			defer wg.Done()
			<-release
			return nil
		},
	}).Run()

	assert.Less(t, time.Since(start), 2*time.Second, "任务体不响应取消时，到点即返回，不等任务体")
	assert.Equal(t, int64(1), failedJobsCount(t, db, jobName), "超时轮应落一条失败记录")
	reason := latestFailedJobReason(t, db, jobName)
	assert.True(t, strings.HasPrefix(reason, "超时："), "超时轮的原因应以「超时：」开头（实际：%q）", reason)
}

// TestJobTimeoutPrecedence 超时优先级：任务级 > 配置 > 缺省；0 表示关闭。
func TestJobTimeoutPrecedence(t *testing.T) {
	savedJob := config.Current().Job
	t.Cleanup(func() { config.Current().Job = savedJob })

	int64Ptr := func(v int64) *int64 { return &v }
	cases := []struct {
		name string
		job  time.Duration
		cfg  *int64
		want time.Duration
	}{
		{"both unset falls back to default", 0, nil, config.DefaultJobTimeout},
		{"cfg zero disables timeout", 0, int64Ptr(0), 0},
		{"cfg positive applies seconds", 0, int64Ptr(90), 90 * time.Second},
		{"job overrides cfg positive", 5 * time.Second, int64Ptr(90), 5 * time.Second},
		{"job overrides cfg zero", 5 * time.Second, int64Ptr(0), 5 * time.Second},
		{"job overrides default when cfg unset", 5 * time.Second, nil, 5 * time.Second},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			config.Current().Job.Timeout = c.cfg
			assert.Equal(t, c.want, jobTimeoutOf(registry.Job{Timeout: c.job}))
		})
	}
}

// TestWrapAppliesTimeoutToRoundCtx 包装链把解析后的超时施加到轮次 ctx：
// 配置未设时有默认 deadline，显式 0 时无 deadline。
func TestWrapAppliesTimeoutToRoundCtx(t *testing.T) {
	silenceGlobalLog(t)

	savedJob := config.Current().Job
	t.Cleanup(func() { config.Current().Job = savedJob })

	s := New(context.Background()).(*server)

	config.Current().Job.Timeout = nil
	var hasDeadline bool
	var remaining time.Duration
	s.wrap(registry.Job{
		Name: "unit.deadline-default",
		Run: func(ctx context.Context) error {
			dl, ok := ctx.Deadline()
			hasDeadline = ok
			if ok {
				remaining = time.Until(dl)
			}
			return nil
		},
	}).Run()
	assert.True(t, hasDeadline, "未配置超时时轮次 ctx 应有默认 deadline")
	assert.Greater(t, remaining, 55*time.Minute, "默认超时为 1 小时，剩余时间应大于 55 分钟")

	zero := int64(0)
	config.Current().Job.Timeout = &zero
	hasDeadline = true
	s.wrap(registry.Job{
		Name: "unit.deadline-disabled",
		Run: func(ctx context.Context) error {
			_, hasDeadline = ctx.Deadline()
			return nil
		},
	}).Run()
	assert.False(t, hasDeadline, "配置为 0 时关闭超时，轮次 ctx 不应有 deadline")
}
