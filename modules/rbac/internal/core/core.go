// Package core rbac 领域引擎：状态机、流转规则、共享编排，
// 被所有面与 facade 共用；数据可见范围由调用方构造 scope 显式传入，
// core 永不自行取「当前用户」。
package core

import (
	"context"
	"log/slog"
)

// RouteProfile 当前登录者 profile 路由（面路由注册与守卫本人自助放行共用，
// 两处取同一常量免字面分叉；完整路由模板 = facepath.Prefix("admin", "rbac")
// + RouteProfile）。
const RouteProfile = "/profile"

// RunRbac rbac 定时任务/命令的公共入口（骨架）。
func RunRbac(ctx context.Context) error {
	slog.DebugContext(ctx, "rbac core run")
	return nil
}
