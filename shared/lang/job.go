package lang

import (
	"context"
	"log/slog"

	"server-api/internal/global"
	"server-api/internal/registry"
)

// lockerFn 缺省 global.Locker；测试注入桩，本包只验证解锁语境。
var lockerFn = global.Locker

// RegisterCommands 注册平台级命令（lang:reload：并发锁保护的 language pack 重载）。
func RegisterCommands() {
	registry.RegisterCommand(registry.Command{
		Name: "lang:reload",
		Run: func(ctx context.Context, args map[string]string) error {
			// 并发锁（jobTask:{业务域}:{动作} 约定）
			key := "jobTask:lang:reload"
			locker, err := lockerFn()
			if err != nil {
				return err
			}
			if err := locker.Lock(ctx, key); err != nil {
				slog.WarnContext(ctx, "skip, get lock failed", "key", key, "err", err)
				return nil
			}
			// 解锁不得用可能已取消的命令 ctx——cmd.timeout 包裹后退出路径 ctx 已取消，
			// 解锁失败即锁残留挡后续重载；同失败重放、定时任务解锁先例。
			defer func() { _ = locker.UnLock(context.Background(), key) }()

			return Init(ctx)
		},
	})
}
