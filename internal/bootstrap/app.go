package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/gomooth/framework/app"
	"github.com/gomooth/xerror"

	"server-api/internal/bootstrap/internal/watcher"
	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/internal/secrets"
	"server-api/internal/server/adminport"
	"server-api/internal/server/crontab"
	"server-api/internal/server/openapiport"
	"server-api/internal/server/queuer"
	"server-api/internal/server/userport"
	"server-api/internal/telemetry"
	"server-api/shared/lang"
)

func initialize(cnf Param, localname string) error {
	// 加载配置（localname 由调用方一次解析：远程 URL 已下载落盘、显式
	// 本地路径快速返回——此处不再二次解析）
	warnings, err := global.ParseConfig(localname)
	if nil != err {
		return fmt.Errorf("parser config file failed: %w", err)
	}

	// 初始化日志
	if err := global.InitLogger(cnf.LogCategory()); err != nil {
		return fmt.Errorf("init logger failed: %w", err)
	}

	// 配置告警在日志器就位后输出——解析先于日志初始化，直接输出只到标准
	// 错误流、进不了文件日志
	config.LogWarnings(warnings)

	// 初始化 ID 生成器（配置越界启动即报；多实例部署须各配不同
	// idgen_worker_id——见 docs/configuration.md）
	if err := global.InitIDGen(global.Config().App.IDGenWorkerID); err != nil {
		return fmt.Errorf("init idgen failed: %w", err)
	}

	// 初始化凭证加密（[app].encryption_key；留空 = 不启用，非法密钥启动即报）
	if err := secrets.Init(global.Config().App.EncryptionKey); err != nil {
		return fmt.Errorf("init secrets failed: %w", err)
	}

	// 初始化链路追踪（DB 之前：gorm/redis 的 span 插件需 provider 先就位；
	// 配置未开时零副作用）
	if err := telemetry.Init(); err != nil {
		return fmt.Errorf("init trace failed: %w", err)
	}

	// Release 注册先于 InitDataBase（LIFO）：DB/Redis 先关，trace flush 收尾
	global.RegisterRelease(telemetry.Shutdown)

	// 初始化db
	if err := global.InitDataBase(); err != nil {
		return fmt.Errorf("init db connect failed: %w", err)
	}

	return nil
}

func Boot(cnf Param) error {
	// 一次性解析配置落盘路径：远程 URL 仅此下载一次，后续 initialize/
	// watcher/热重载统一走本地路径（重载读本地文件，不触发远程重下载
	// ——回调若用原始 URL 会形成「事件→重下载→rename→新事件」循环）
	localname, err := global.GetConfigFilename(cnf.ConfigFilename)
	if err != nil {
		return fmt.Errorf("resolve config file failed: %w", err)
	}

	if err := initialize(cnf, localname); nil != err {
		return fmt.Errorf("initialize failed: %w", err)
	}

	ctx := context.Background()

	// 平台设施迁移注册（模块迁移已由清单 RegisterAll 登记；audit 表随启动态
	// 配置门控——enabled=false（缺省）不登记不建表）
	registerPlatformMigrations()

	// 初始化数据（迁移：分布式所有权，auto_migrate 门控）
	if err := global.MigrateData(); err != nil {
		return failRelease(fmt.Errorf("migrate data failed: %w", err))
	}

	// 执行模块启动钩子（经装配清单登记，如 account 管理员种子）
	for _, hook := range registry.BootHooks() {
		if err := hook(ctx); err != nil {
			return failRelease(fmt.Errorf("boot hook failed: %w", err))
		}
	}

	// 执行形态作用域启动钩子（全量钩子之后；只跑本进程运行形态的作用域——
	// 同一镜像分进程部署时，只属于 api 进程的启动职责不进 worker 进程）
	if err := runScopedBootHooks(ctx, cnf.Mode); err != nil {
		return failRelease(err)
	}

	// 初始化语言包
	if err := lang.Init(ctx); nil != err {
		return failRelease(xerror.Wrap(err, "lang init failed"))
	}

	// 注册 apps
	apps := app.NewManager(
		app.WithLogger(global.Log),
	)

	// 注册 配置文件监听器（localname：Boot 头部已解析——watcher 监听本地
	// 落盘文件，事件回调重读该文件；解析失败已在 Boot 头部 fail-loud）
	if global.Config().App.WatchConfigEnabled {
		slog.Debug("watch config file charge enabled")
		apps.Register(watcher.NewFileServer(ctx, localname, func(ev fsnotify.Event) error {
			// 配置文件被修改/替换，则更新全局配置。
			// 原子保存表现为 Write 或 Create（rename 落位），两者都触发重载
			if ev.Op.Has(fsnotify.Write) || ev.Op.Has(fsnotify.Create) {
				return reloadConfig(localname)
			}
			return nil
		}))
	}

	// pprof 调试服务（[app].pprof_enabled 控制；默认 127.0.0.1:6060）
	if global.Config().App.PProfEnabled {
		apps.Register(newPProfApp(global.Config().App.PProfAddr))
	}

	// Prometheus 指标出口（[app.metrics].enabled + prom_addr 门控；
	// 默认 127.0.0.1:6061 仅本机）——handler 由 telemetry.Init 装配，
	// 未构建（nil）时跳过监听
	if global.Config().App.Metrics.Enabled && global.Config().App.Metrics.PromAddr != "" {
		if h := telemetry.PromHandler(); h != nil {
			apps.Register(newMetricsApp(global.Config().App.Metrics.PromAddr, h))
		}
	}

	// 注册应用服务
	for _, server := range cnf.RegisterServers {
		switch server {
		case InitServerTypeUser:
			apps.Register(userport.New(ctx))
		case InitServerTypeAdmin:
			apps.Register(adminport.New(ctx))
		case InitServerTypeOpenAPI:
			apps.Register(openapiport.New(ctx))
		case InitServerTypeCronjob:
			apps.Register(crontab.New(ctx))
		case InitServerTypeConsumer:
			apps.Register(queuer.New(ctx))
		}
	}

	// 阻塞直至收到中断信号或启动失败返回；返回值含启动/关闭过程中的错误
	runErr := apps.Run(ctx)

	// 无论 Run 成败，先关消息生产者再释放基础设施资源（Redis/Cache/DB 等），LIFO 顺序
	releasePlatform()
	return runErr
}

// releasePlatform 平台停机收尾：先关闭消息生产者，再释放基础设施资源（LIFO 顺序）。
// 两段各自独立 15 秒超时，生产者关闭卡死不得挤占设施释放预算。
func releasePlatform() {
	prodCtx, prodCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer prodCancel()
	if err := mqhelper.ShutdownProducer(prodCtx); err != nil {
		slog.Error("mq producer shutdown failed", "err", err)
	} else {
		slog.Info("mq producer shutdown")
	}

	releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer releaseCancel()
	if err := global.Release(releaseCtx); err != nil {
		slog.Error("global release failed", "err", err)
	}
}

// failRelease 启动中段失败（迁移/钩子/语言包）先释放已初始化设施再返回
// 原错误——与 Command 失败路径对称（OTLP 缓冲 span flush、DB/Redis 释放，
// 而非依赖进程退出兜底）。Release 幂等，与 Run 之后的收尾释放共存安全。
func failRelease(err error) error {
	releaseCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if rerr := global.Release(releaseCtx); rerr != nil {
		slog.Error("boot failure release failed", "err", rerr)
	}
	return err
}

// reloadConfig 重解析并 Swap：不可热重载段（构造期定型——端口监听/
// isolation 前缀/会话键空间/链路装配/基础设施连接，清单见
// config.DiffUnhotReloadable）变更时告警「需重启」——半新半旧形态无
// 告警是最险的：看似生效实则旧值仍在跑（app.env 翻转实时改变
// Env().IsProd() 判定而 gin mode 已定型）。
func reloadConfig(filename string) error {
	old := config.Current()
	warnings, err := global.ParseConfig(filename)
	if err != nil {
		return err
	}
	config.LogWarnings(warnings)
	if changed := config.DiffUnhotReloadable(old, config.Current()); len(changed) > 0 {
		slog.Warn("config reloaded with fields requiring restart", "fields", strings.Join(changed, ", "))
	}
	return nil
}
