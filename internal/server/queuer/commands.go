// commands.go 失败闭环平台命令（production-ready item 4，经本包登记——
// 依赖已聚（registry/mqhelper/failedstore/global），语义归消费运行器域）：
//
//	./main -mode=cmd -cmd.name=failed:list   [-cmd.args=target:listeners,page:1,size:20]
//	./main -mode=cmd -cmd.name=failed:replay -cmd.args=target:listeners,id:12
//	./main -mode=cmd -cmd.name=failed:replay -cmd.args=target:jobs,name:example.simple
//	./main -mode=cmd -cmd.name=failed:mark   -cmd.args=target:listeners,id:12[,compensated:true]
//	./main -mode=cmd -cmd.name=failed:mark   -cmd.args=target:jobs,id:8[,compensated:true]
//
// replay 的生产者按 [consumer].engine 构造（消费方在哪条总线就投回哪条，
// 与 [producer].engine 独立、两段不一致也不投错）；不做自动重试/自动重放
// （毒消息人工确认前置，反目标）。
package queuer

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/internal/store/failedstore"
)

// RegisterCommands 登记失败闭环命令（由 modules/modules.go 装配清单调用）。
func RegisterCommands() {
	registry.RegisterCommand(registry.Command{Name: "failed:list", Run: runList})
	registry.RegisterCommand(registry.Command{Name: "failed:replay", Run: runReplay})
	registry.RegisterCommand(registry.Command{Name: "failed:mark", Run: runMark})
}

// runList 分页列出未处理失败记录（target ∈ jobs/listeners，默认 listeners）。
func runList(ctx context.Context, args map[string]string) error {
	target := args["target"]
	if target == "" {
		target = "listeners"
	}
	page := atoiDefault(args["page"], 1)
	size := atoiDefault(args["size"], 20)

	db, err := global.Database().Get("platform")
	if err != nil {
		return err
	}

	recs, total, err := failedstore.ListFailures(ctx, db, target, (page-1)*size, size)
	if err != nil {
		return err
	}

	fmt.Printf("failed:%s 未处理 %d 条（page %d, size %d）\n", target, total, page, size)
	for _, r := range recs {
		if target == "jobs" {
			fmt.Printf("  #%d job=%s args=%s reason=%s\n", r.ID, r.Name, r.Msg, r.Reason)
			continue
		}
		fmt.Printf("  #%d group=%s topic=%s msg=%s reason=%s\n", r.ID, r.Group, r.Topic, r.Msg, r.Reason)
	}
	return nil
}

// runReplay 重放：listener 原始 Msg 按消费引擎投回原 topic；job 按 JobName
// 取当前 Run 闭包重触发一次（并发锁防重放风暴）。
func runReplay(ctx context.Context, args map[string]string) error {
	target := args["target"]
	if target == "" {
		target = "listeners"
	}

	locker, err := global.Locker()
	if err != nil {
		return err
	}
	key := "jobTask:failed:replay"
	if err := locker.Lock(ctx, key); err != nil {
		slog.WarnContext(ctx, "skip, get lock failed", "key", key, "err", err)
		return nil
	}
	defer func() { _ = locker.UnLock(ctx, key) }()

	switch target {
	case "jobs":
		return replayJob(ctx, args["name"])
	case "listeners":
		return replayListener(ctx, args["id"])
	default:
		return fmt.Errorf("unknown target %q (want jobs/listeners)", target)
	}
}

// replayListener 原始 Msg 经消费引擎的生产者投回原 topic。
func replayListener(ctx context.Context, idArg string) error {
	id, err := strconv.ParseUint(idArg, 10, 64)
	if err != nil || id == 0 {
		return fmt.Errorf("invalid listener id %q", idArg)
	}

	db, err := global.Database().Get("platform")
	if err != nil {
		return err
	}
	rec, err := failedstore.GetListenerFailure(ctx, db, id)
	if err != nil {
		return err
	}
	if rec == nil {
		return fmt.Errorf("listener failure #%d not found", id)
	}

	engine := normalizeEngine(config.Current().Consumer.Engine)
	producer, err := mqhelper.EngineProducer(engine)
	if err != nil {
		return fmt.Errorf("replay needs consumer engine %q: %w", engine, err)
	}
	// 重放生产者按次构造按次释放：Start 建连（redis/kafka/rabbit 连接型驱动必经）
	if err := producer.Start(ctx); err != nil {
		return fmt.Errorf("replay producer start (engine %q): %w", engine, err)
	}
	defer func() { _ = producer.Shutdown(ctx) }()

	if err := producer.Produce(ctx, rec.Topic, []byte(rec.Msg)); err != nil {
		return fmt.Errorf("replay listener #%d: %w", id, err)
	}
	slog.InfoContext(ctx, "replayed listener failure", "id", id, "topic", rec.Topic, "engine", engine)
	return nil
}

// replayJob 按 JobName 从 registry 取当前 Run 闭包重触发一次。
func replayJob(ctx context.Context, name string) error {
	if name == "" {
		return fmt.Errorf("replay job needs name arg")
	}
	for _, j := range registry.Jobs() {
		if j.Name == name {
			if err := j.Run(ctx); err != nil {
				return fmt.Errorf("replay job %q: %w", name, err)
			}
			slog.InfoContext(ctx, "replayed job", "name", name)
			return nil
		}
	}
	return fmt.Errorf("job %q not found in registry", name)
}

// runMark 标记失败记录已处理（compensated=true 记补偿态；target ∈
// listeners/jobs，默认 listeners）。
func runMark(ctx context.Context, args map[string]string) error {
	target := args["target"]
	if target == "" {
		target = "listeners"
	}
	if target != "listeners" && target != "jobs" {
		return fmt.Errorf("mark only supports listeners/jobs (got %q)", target)
	}

	id, err := strconv.ParseUint(args["id"], 10, 64)
	if err != nil || id == 0 {
		return fmt.Errorf("invalid %s id %q", target, args["id"])
	}
	compensated := strings.EqualFold(args["compensated"], "true")

	db, err := global.Database().Get("platform")
	if err != nil {
		return err
	}
	switch target {
	case "jobs":
		if err := failedstore.MarkJobHandled(ctx, db, id, compensated); err != nil {
			return fmt.Errorf("mark job #%d: %w", id, err)
		}
	default:
		if err := failedstore.MarkListenerHandled(ctx, db, id, compensated); err != nil {
			return fmt.Errorf("mark listener #%d: %w", id, err)
		}
	}
	slog.InfoContext(ctx, "marked failure handled", "target", target, "id", id, "compensated", compensated)
	return nil
}

// atoiDefault 带缺省的整数解析。
func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < 1 {
		return def
	}
	return v
}
