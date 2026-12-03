// Package core example 领域引擎：状态机、流转规则、共享编排，
// 被所有面与 facade 共用；数据可见范围由调用方构造 scope 显式传入，
// core 永不自行取「当前用户」。
package core

import (
	"context"
	"log/slog"

	"server-api/modules/account"
)

// RunExample example 定时任务/命令的公共入口（骨架）。
func RunExample(ctx context.Context) error {
	return runCommon(ctx)
}

// runCommon 公共逻辑：facade 只读消费示范（跨模块契约， 红线）。
func runCommon(ctx context.Context) error {
	if briefs, err := account.Facade.UserBriefs(ctx, 1); err == nil && len(briefs) > 0 {
		slog.DebugContext(ctx, "example facade demo: account.Facade.UserBriefs", "id", briefs[0].ID, "nickname", briefs[0].Nickname)
	} else if err != nil {
		slog.DebugContext(ctx, "example facade demo: account unavailable", "err", err)
	}

	slog.DebugContext(ctx, "example job, only print")
	return nil
}
