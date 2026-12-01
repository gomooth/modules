package lang

import (
	"context"
	"log/slog"

	"server-api/internal/global"
	"server-api/internal/registry"
)

// RegisterCommands 注册平台级命令（lang:reload：并发锁保护的 language pack 重载）。
func RegisterCommands() {
	registry.RegisterCommand(registry.Command{
		Name: "lang:reload",
		Run: func(ctx context.Context, args map[string]string) error {
			// 并发锁（jobTask:{业务域}:{动作} 约定）
			key := "jobTask:lang:reload"
			locker, err := global.Locker()
			if err != nil {
				return err
			}
			if err := locker.Lock(ctx, key); err != nil {
				slog.WarnContext(ctx, "skip, get lock failed", "key", key, "err", err)
				return nil
			}
			defer func() { _ = locker.UnLock(ctx, key) }()

			return Init(ctx)
		},
	})
}
