package bootstrap

import (
	"context"
	"fmt"

	"server-api/internal/registry"
)

// modeScopes 把 -mode 运行形态（原值）映射为本进程的启动钩子作用域集合：形态
// 作用域启动钩子（registry.RegisterBootHookScoped）只在作用域落在集合内时
// 执行。单形态与其别名映射到自身；worker 是 cronjob+consumer 的组合形态（与
// -mode=worker 注册的两个运行器一致）；未知形态（含一次性命令 cmd/command、
// 空值）返回 nil——不执行任何形态作用域钩子。形态名取 registry.Mode* 常量
// （与 cmd/server/main.go 的装配 switch 同一组，不再各写一份字符串表）。
func modeScopes(mode string) []string {
	switch mode {
	case registry.ModeAll:
		return []string{registry.ScopeUser, registry.ScopeAdmin, registry.ScopeOpenAPI, registry.ScopeCronjob, registry.ScopeConsumer}
	case registry.ModeWorker:
		return []string{registry.ScopeCronjob, registry.ScopeConsumer}
	case registry.ModeCron, registry.ModeJob, registry.ModeCronjob:
		return []string{registry.ScopeCronjob}
	case registry.ModeConsumer:
		return []string{registry.ScopeConsumer}
	case registry.ModeUser:
		return []string{registry.ScopeUser}
	case registry.ModeAdmin:
		return []string{registry.ScopeAdmin}
	case registry.ModeOpenAPI:
		return []string{registry.ScopeOpenAPI}
	default:
		return nil
	}
}

// runScopedBootHooks 按 mode 映射的作用域集合执行形态作用域启动钩子（在全量
// 启动钩子之后）：作用域序=modeScopes 给出的顺序，同作用域内按注册序；任一
// 钩子失败即返回（错误点名作用域并保留原错误），其后的钩子不再执行。
func runScopedBootHooks(ctx context.Context, mode string) error {
	for _, scope := range modeScopes(mode) {
		for _, hook := range registry.BootHooksScoped(scope) {
			if err := hook(ctx); err != nil {
				return fmt.Errorf("scoped boot hook %s failed: %w", scope, err)
			}
		}
	}
	return nil
}
