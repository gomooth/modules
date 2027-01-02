package bootstrap

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/internal/telemetry"
	"server-api/testhelper"
)

// TestBootFailureReleases 启动中段失败（迁移后钩子段）必须走资源释放：
// 与 Command 失败路径对称（OTLP 缓冲 span flush、DB/Redis 释放），而非
// 直接返回由进程退出兜底。释放发生的可观测判据：released 标志置位后
// RegisterRelease 触发生命周期倒置 panic（release.go 守护语义复用）。
func TestBootFailureReleases(t *testing.T) {
	// 复位全局态 + 重建 trace provider（command_test 同款清理：本用例的
	// Release 链会 Shutdown TestMain 装配的 provider，后续用例的 span
	// 断言依赖 recording——Enabled 内存态置回后 Init 重建）
	t.Cleanup(func() {
		global.ResetForTest()
		registry.ResetForTest()
		config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 1}
		if err := telemetry.Init(); err != nil {
			t.Errorf("用例后重建 trace provider 失败（后续 span 断言将失效）: %v", err)
		}
	})

	registry.RegisterBootHook(func(ctx context.Context) error {
		return errors.New("boot hook boom")
	})

	confPath, err := testhelper.ConfigPathOrExample()
	require.NoError(t, err)

	err = Boot(Param{ConfigFilename: confPath})
	require.Error(t, err, "失败钩子应使 Boot 返回错误")
	assert.Contains(t, err.Error(), "boot hook")

	assert.Panics(t, func() {
		global.RegisterRelease(func(ctx context.Context) error { return nil })
	}, "失败路径应已执行 Release（released 置位，后续注册触发倒置守护）")
}

// TestBootWorkerRunsOnlyWorkerScopedHooks Boot 按运行形态接线形态作用域启动钩子
// （此前只有 runScopedBootHooks 的函数级用例，Boot → 形态名 → 钩子这一段没有
// 自动化覆盖）：以 Mode=worker 走 Boot 到失败路径（consumer 作用域的钩子失败）
// ——cronjob 作用域的钩子先执行、admin 作用域的钩子不得执行，失败后照常释放资源。
func TestBootWorkerRunsOnlyWorkerScopedHooks(t *testing.T) {
	// 复位全局态与注册态（同 TestBootFailureReleases 的清理：Release 链会关闭
	// TestMain 装配的 trace provider，用例后重建）
	t.Cleanup(func() {
		global.ResetForTest()
		registry.ResetForTest()
		config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 1}
		if err := telemetry.Init(); err != nil {
			t.Errorf("用例后重建 trace provider 失败（后续 span 断言将失效）: %v", err)
		}
	})
	registry.ResetForTest()
	global.ResetForTest()

	var order []string
	registry.RegisterBootHookScoped(registry.ScopeAdmin, func(ctx context.Context) error {
		order = append(order, "admin")
		return nil
	})
	registry.RegisterBootHookScoped(registry.ScopeCronjob, func(ctx context.Context) error {
		order = append(order, "cronjob")
		return nil
	})
	boom := errors.New("consumer scoped hook boom")
	registry.RegisterBootHookScoped(registry.ScopeConsumer, func(ctx context.Context) error {
		order = append(order, "consumer")
		return boom
	})

	confPath, err := testhelper.ConfigPathOrExample()
	require.NoError(t, err)

	err = Boot(Param{ConfigFilename: confPath, Mode: registry.ModeWorker})

	require.Error(t, err, "consumer 作用域钩子失败应使 Boot 返回错误")
	assert.ErrorIs(t, err, boom, "错误应保留钩子原错误")
	assert.Equal(t, []string{"cronjob", "consumer"}, order,
		"worker 形态只执行 cronjob/consumer 作用域的钩子，admin 作用域不得执行")

	assert.Panics(t, func() {
		global.RegisterRelease(func(ctx context.Context) error { return nil })
	}, "失败路径应已执行 Release（released 置位，后续注册触发倒置守护）")
}
