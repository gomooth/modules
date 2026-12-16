package bootstrap

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/registry"
)

// TestModeScopes 运行形态 → 形态作用域启动钩子的作用域集合（纯函数）：all=五形态
// 全集；单形态与其别名各映射到自身；worker=cronjob+consumer；未知形态（含一次性
// 命令 cmd/command 与空值）返回 nil——不执行任何形态作用域钩子。
func TestModeScopes(t *testing.T) {
	all := []string{"user", "admin", "openapi", "cronjob", "consumer"}

	cases := []struct {
		mode string
		want []string
	}{
		{"all", all},
		{"admin", []string{"admin"}},
		{"user", []string{"user"}},
		{"openapi", []string{"openapi"}},
		{"worker", []string{"cronjob", "consumer"}},
		{"cronjob", []string{"cronjob"}},
		{"cron", []string{"cronjob"}},
		{"job", []string{"cronjob"}},
		{"consumer", []string{"consumer"}},
	}
	for _, c := range cases {
		t.Run(c.mode, func(t *testing.T) {
			assert.Equal(t, c.want, modeScopes(c.mode))
		})
	}

	for _, mode := range []string{"", "cmd", "command", "ALL", "unknown"} {
		assert.Nil(t, modeScopes(mode), "未知形态 %q 应返回 nil", mode)
	}
}

// TestRunScopedBootHooks 形态作用域启动钩子按 -mode 映射执行：只执行本形态作用域
// 集合内的钩子，作用域序=modeScopes 给出的顺序；不在集合内的作用域不得执行
// （admin 作用域的常驻同步器不进 worker 进程）；未知形态一个都不执行。
func TestRunScopedBootHooks(t *testing.T) {
	t.Cleanup(registry.ResetForTest)

	var order []string
	for _, scope := range []string{"admin", "consumer", "cronjob"} {
		registry.RegisterBootHookScoped(scope, func(ctx context.Context) error {
			order = append(order, scope)
			return nil
		})
	}

	require.NoError(t, runScopedBootHooks(context.Background(), "worker"))
	assert.Equal(t, []string{"cronjob", "consumer"}, order, "worker=cronjob+consumer：admin 作用域钩子不得执行")

	order = nil
	require.NoError(t, runScopedBootHooks(context.Background(), "admin"))
	assert.Equal(t, []string{"admin"}, order, "admin 形态只执行 admin 作用域钩子")

	order = nil
	require.NoError(t, runScopedBootHooks(context.Background(), "cmd"))
	assert.Empty(t, order, "未知形态不执行任何形态作用域钩子")
}

// TestRunScopedBootHooksFailsLoud 形态作用域钩子失败即返回：错误可经 errors.Is
// 定位到钩子原错误并点名作用域，其后的钩子不再执行——与全量启动钩子同一
// fail-loud 契约（启动期错误不吞）。
func TestRunScopedBootHooksFailsLoud(t *testing.T) {
	t.Cleanup(registry.ResetForTest)

	boom := errors.New("scoped hook boom")
	var consumerHit bool
	registry.RegisterBootHookScoped("cronjob", func(ctx context.Context) error { return boom })
	registry.RegisterBootHookScoped("consumer", func(ctx context.Context) error {
		consumerHit = true
		return nil
	})

	err := runScopedBootHooks(context.Background(), "worker")
	require.Error(t, err, "钩子失败必须上抛")
	assert.ErrorIs(t, err, boom, "错误应保留钩子原错误")
	assert.Contains(t, err.Error(), "cronjob", "错误应点名失败的作用域")
	assert.False(t, consumerHit, "失败钩子之后的钩子不再执行")
}
