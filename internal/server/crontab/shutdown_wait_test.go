package crontab

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/robfig/cron/v3"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
)

// TestShutdownWaitsForRunningJob 停机等待在跑任务收尾：Shutdown 应等
// cron 的在跑轮次完成（曾经只 Stop() 硬杀——在跑轮次失败不落库，恰是
// 最需留痕的路径）。等待上限 10s（超时放弃并 Warn）。
func TestShutdownWaitsForRunningJob(t *testing.T) {
	// locker/DB 不依赖：本用例只测 Stop 等待语义（lockedJob/decorator
	// 属 register 路径，另行覆盖）
	_ = global.BuildParam

	c := cron.New()
	var once sync.Once
	started := make(chan struct{})
	done := make(chan struct{})
	_, err := c.AddFunc("@every 500ms", func() {
		once.Do(func() { close(started) })
		time.Sleep(2 * time.Second)
		select {
		case <-done:
		default:
			close(done)
		}
	})
	require.NoError(t, err)
	c.Start()
	defer c.Stop()

	<-started // 确认一轮已在跑

	s := server{c: c}
	t0 := time.Now()
	require.NoError(t, s.Shutdown(context.Background()))
	elapsed := time.Since(t0)

	require.GreaterOrEqual(t, elapsed, 1500*time.Millisecond,
		"Shutdown 应等待在跑任务收尾（曾经硬杀：Stop 后立即返回）")
	select {
	case <-done:
	default:
		t.Fatal("Shutdown 返回时在跑任务应已完成")
	}
}
