// Package example 示例模块：脚手架生成物的范本。
// 演示一个模块如何登记定时任务、一次性命令、消费者（redis 单引擎演示），
// 如何经 facade 只读消费其他模块（account），以及 internal/core 的
// 消息词汇表与生产范本（消费与生产共享同一 topic 常量）。
package example

import (
	"context"
	"fmt"
	"log/slog"

	fwmod "github.com/gomooth/framework/module"

	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/modules/account"
	"server-api/modules/example/consumer"
	"server-api/modules/example/internal/core"
)

// module 模块生命周期协议实现（私有；装配清单经 Module 消费其两个相位）。
type module struct{}

// Register 装配入口：登记本模块的任务/命令/消费者（由 modules/modules.go 清单调用）。
func (m *module) Register() {
	// 定时任务示例：每 10 分钟执行
	registry.RegisterJob(registry.Job{
		Name: "example.simple",
		Spec: "*/10 * * * *",
		Run:  RunExample,
	})

	// 一次性命令示例：-mode=cmd -cmd.name=example-simple -cmd.args=ver:v1
	registry.RegisterCommand(registry.Command{
		Name: "example-simple",
		Run: func(ctx context.Context, args map[string]string) error {
			version := args["ver"]
			if version == "" {
				version = args["version"]
			}
			fmt.Printf("example simple job args: version=%s, isTest=%v\n", version, args["test"] != "")
			if err := runCommon(ctx); err != nil {
				return err
			}
			// 生产范本调用示范（容错）：生产失败仅告警，命令仍成功
			if err := core.PublishTest(ctx, []byte("example-produce-demo")); err != nil {
				slog.WarnContext(ctx, "example publish demo failed", "err", err)
			}
			return nil
		},
	})

	// 消费者示例：redis 引擎声明（引擎由 [consumer].engine 决定，业务处理在面 consumer/）
	registry.RegisterConsumer(registry.Consumer{
		Engine: "redis",
		Topic:  core.TopicTest,
		Handle: mqhelper.BridgeHandler(consumer.TestHandler),
	})

	// NOTE: 新面登记加在此处之前
	// NOTE: 新任务登记加在此处之前
	// NOTE: 新命令登记加在此处之前
	// NOTE: 新消费者登记加在此处之前
}

// RunExample 定时任务入口（cron 包装由 crontab 运行器统一处理）。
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

// Release 释放模块资源（当前无模块级资源）。
func (m *module) Release(ctx context.Context) error {
	return nil
}

// Module 模块生命周期实例（清单唯一消费；本行即编译期闭环点：缺任一方法编译失败）。
var Module fwmod.IModule = &module{}
