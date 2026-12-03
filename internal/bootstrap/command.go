package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	pkgtelemetry "github.com/gomooth/framework/telemetry"
	"go.opentelemetry.io/otel/codes"

	"server-api/internal/global"
	"server-api/internal/registry"
)

// Command 执行一次性命令（-mode=cmd）：命令经 registry 装配清单登记。
func Command(cnf Param) error {
	// 一次性解析配置落盘路径（远程 URL 仅此下载一次；与 Boot 同构）
	localname, err := global.GetConfigFilename(cnf.ConfigFilename)
	if err != nil {
		return fmt.Errorf("resolve config file failed: %w", err)
	}

	if err := initialize(cnf, localname); nil != err {
		return fmt.Errorf("initialize failed: %w", err)
	}

	conf := cnf.CMDParam
	ctx := context.Background()

	// runErr：命令执行失败上抛（一次性命令是批任务语义——失败必须 exit
	// 非零，CI/脚本消费方不得拿到假成功）；先记录、待 Release 后返回，
	// 失败路径同样释放资源（不因命令失败泄漏连接）。
	var runErr error

	if cmd, ok := registry.CommandByName(conf.Name); ok {
		// cmd.timeout 接线（>0 秒时包裹执行超时）
		if conf.Timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Duration(conf.Timeout)*time.Second)
			defer cancel()
		}

		// cmd 根 span（tracer 名 "cmd"、span 名 "cmd <name>"）：timeout 包裹
		// 保持在外层——timeout ctx 为父、span ctx 为子，超时取消可被 span
		// 内逻辑观察
		cmdCtx, span := pkgtelemetry.Tracer("cmd").Start(ctx, "cmd "+conf.Name)
		defer span.End()

		// 命令体 panic 就地捕获（批任务语义：转失败上抛 → main 非零退出，
		// 进程不得被 panic 裸杀——裸杀只有 stderr、日志采集通道不可达）；
		// span 标记 Error（recover defer 注册于 span 创建后，先于 End 执行）
		// + 日志带堆栈（slog default 已由 InitLogger 指向文件日志）
		func() {
			defer func() {
				if r := recover(); r != nil {
					perr := fmt.Errorf("command %s panic: %v", conf.Name, r)
					span.RecordError(perr)
					span.SetStatus(codes.Error, perr.Error())
					slog.ErrorContext(cmdCtx, "command panic",
						"task", conf.Name, "args", conf.Args,
						"panic", r, "stack", string(debug.Stack()))
					runErr = perr
				}
			}()
			if err := cmd.Run(cmdCtx, parseCMDArgs(conf.Args)); nil != err {
				runErr = fmt.Errorf("command %s failed: %w", conf.Name, err)
			}
		}()
		if runErr != nil {
			slog.ErrorContext(cmdCtx, "command failed", "task", conf.Name, "args", conf.Args, "err", runErr)
		}

		// 根 span 显式 End：须先于下方 global.Release（LIFO 末位是
		// telemetry.Shutdown）——defer 版要到函数返回才触发，晚于 provider
		// 关停，SDK 会丢弃根 span（OTLP 树缺根）。span.End 幂等，defer
		// 保留作提前返回等错误路径兜底。
		span.End()
	} else {
		// 未知名同样失败上抛（fail loud）：-cmd.name 拼错若 exit 0，CI/脚本
		// 消费方拿到假成功，故障转移到运行期别处以 fail-secure 拒绝的形态爆发
		slog.Warn("command not found", "task", conf.Name)
		runErr = fmt.Errorf("unknown command: %s", conf.Name)
	}

	slog.Info("command done", "name", conf.Name)

	// 一次性命令同样释放 initialize 阶段注册的基础设施资源（模式对齐 Boot）
	releaseCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := global.Release(releaseCtx); err != nil {
		slog.Error("global release failed", "err", err)
	}

	return runErr
}

// parseCMDArgs 将 "k:v" 形态的参数解析为 map（沿用 helper.NewCMDArgs 的约定）。
func parseCMDArgs(args []string) map[string]string {
	m := make(map[string]string, len(args))
	for _, a := range args {
		if i := strings.Index(a, ":"); i > 0 {
			m[a[:i]] = a[i+1:]
		}
	}
	return m
}
