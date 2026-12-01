// Package consumer example 模块消费者面（薄：引擎无关的处理器声明，
// ）；topic 词汇表在 internal/core（消费与生产共享），
// 引擎构造统一走平台 engines.go 注册表。
package consumer

import (
	"context"
	"log/slog"

	"github.com/gomooth/mq"
)

// TestHandler 示例 redis 消费者处理器（模块只声明 registry.Consumer{Engine: "redis",
// Handle: ...}，引擎由 [consumer].engine 决定）。
var TestHandler mq.IHandler = mq.FuncHandler(func(ctx context.Context, msg mq.Message) error {
	slog.InfoContext(ctx, "example consumer receive", "queue", msg.Queue, "data", string(msg.Data))
	return nil
})
