package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	pkgtelemetry "github.com/gomooth/framework/telemetry"

	"server-api/internal/global"
	"server-api/internal/registry"
)

// Command 执行一次性命令（-mode=cmd）：命令经 registry 装配清单登记。
func Command(cnf Param) error {
	if err := initialize(cnf); nil != err {
		return fmt.Errorf("initialize failed: %w", err)
	}

	conf := cnf.CMDParam
	ctx := context.Background()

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

		if err := cmd.Run(cmdCtx, parseCMDArgs(conf.Args)); nil != err {
			slog.ErrorContext(cmdCtx, "command failed", "task", conf.Name, "args", conf.Args, "err", err)
		}

		// 根 span 显式 End：须先于下方 global.Release（LIFO 末位是
		// telemetry.Shutdown）——defer 版要到函数返回才触发，晚于 provider
		// 关停，SDK 会丢弃根 span（OTLP 树缺根）。span.End 幂等，defer
		// 保留作提前返回等错误路径兜底。
		span.End()
	} else {
		// 沿用现状语义：未知名 warn 不致命
		slog.Warn("command not found", "task", conf.Name)
	}

	slog.Info("command done", "name", conf.Name)

	// 一次性命令同样释放 initialize 阶段注册的基础设施资源（模式对齐 Boot）
	releaseCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := global.Release(releaseCtx); err != nil {
		slog.Error("global release failed", "err", err)
	}

	return nil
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
