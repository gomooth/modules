// commands.go 失败闭环平台命令（经本包登记——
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
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/gomooth/pkg/job"
	"github.com/gomooth/xerror"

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
	// 解锁不得用已取消的命令 ctx（cmd.timeout 包裹后退出路径 ctx 已取消，
	// 脚本调用失败即锁残留挡后续重放）——同 crontab 轮次教训先例
	defer func() { _ = locker.UnLock(context.Background(), key) }()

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

// replayLockerFn 锁获取注入缝（缺省 global.Locker；测试注入桩——
// redislock 同实例本地重入，跨实例互斥语义归家族仓，本包只测分支逻辑）。
var replayLockerFn = global.Locker

// replayJob 按 JobName 从 registry 取当前 Run 闭包重触发一次：经 pkg
// 包装链（日志/失败落库 failed_jobs/轮次 span）+ 与定时调度同键互斥
// （jobTask:<name>——锁占用=调度器或另一重放在跑，fail-loud 报错而非
// 静默，手动操作者须知没跑成）。
func replayJob(ctx context.Context, name string) error {
	if name == "" {
		return fmt.Errorf("replay job needs name arg")
	}

	lk, err := replayLockerFn()
	if err != nil {
		return fmt.Errorf("replay job %q: locker unavailable: %w", name, err)
	}
	key := "jobTask:" + name
	if err := lk.Lock(ctx, key); err != nil {
		return fmt.Errorf("replay job %q: it is running on another instance (lock %s): %w", name, key, err)
	}
	// 解锁不得用已取消的命令 ctx（同上：防退出路径锁残留）
	defer func() { _ = lk.UnLock(context.Background(), key) }()

	for _, j := range registry.Jobs() {
		if j.Name == name {
			failed := make(chan error, 1)
			saver := func(sctx context.Context, jobName string, in []string, err error) {
				replayFailedSaver(name)(sctx, jobName, in, err)
				select {
				case failed <- err:
				default:
				}
			}
			wrapper := job.NewCronJobWrapper(
				job.WrapWithLogger(global.Log),
				job.WrapWithFailedSaver(saver),
			)
			wrapper.FromCommandJob(ctx, name, replayFuncJob{name: name, run: j.Run}).Run()
			select {
			case err := <-failed:
				return fmt.Errorf("replay job %q: %w", name, err)
			default:
			}
			slog.InfoContext(ctx, "replayed job", "name", name)
			return nil
		}
	}
	return fmt.Errorf("job %q not found in registry", name)
}

// replayFuncJob 将 registry 的 Run 函数适配为 job.ICommandJob（crontab
// 同款形态；端口包互不 import，两处容忍不抽共享）。panic 本地 recover：
// pkg 包装链的 failedSaver 在 panic 路径不可达（recover 抢先吞栈）——
// 此处捕获转错误并补落库，失败闭环在 panic 类上闭合。
type replayFuncJob struct {
	name string
	run  func(context.Context) error
}

func (f replayFuncJob) Run(ctx context.Context, _ ...string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = xerror.Errorf("replay job %q panic: %v", f.name, r)
			replayFailedSaver(f.name)(ctx, f.name, nil, err)
		}
	}()
	return f.run(ctx)
}

// replayFailedSaver 重放失败的落库闭包（JobName 绑真名；与 crontab
// failedSaver 同语义——端口包互不 import，两处容忍，第三处出现再提取）。
func replayFailedSaver(name string) func(ctx context.Context, jobName string, in []string, err error) {
	return func(ctx context.Context, _ string, in []string, err error) {
		ctx = context.WithoutCancel(ctx)
		db, derr := global.Database().Get("platform")
		if derr != nil {
			slog.ErrorContext(ctx, "replay job failed saver get db failed", "err", derr)
			return
		}
		argsBytes, _ := json.Marshal(in)
		payloadBytes, _ := json.Marshal(xerror.ParsePayload(err))
		if serr := failedstore.SaveJobFailure(ctx, db, failedstore.JobFailure{
			Name:    name,
			Args:    string(argsBytes),
			Payload: string(payloadBytes),
			Errors:  xerror.StackTrace(err),
		}); serr != nil {
			slog.ErrorContext(ctx, "replay job failed saver failed", "err", serr)
		}
	}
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
