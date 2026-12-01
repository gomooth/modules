// Package core rbac 领域引擎：状态机、流转规则、共享编排，
// 被所有面与 facade 共用；数据可见范围由调用方构造 scope 显式传入，
// core 永不自行取「当前用户」。
package core

import (
	"context"
	"log/slog"
)

// RunRbac rbac 定时任务/命令的公共入口（骨架）。
func RunRbac(ctx context.Context) error {
	slog.DebugContext(ctx, "rbac core run")
	return nil
}
