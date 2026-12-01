package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/gomooth/framework/app"
	"github.com/gomooth/xerror"

	"server-api/internal/bootstrap/internal/watcher"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/internal/server/adminport"
	"server-api/internal/server/crontab"
	"server-api/internal/server/openapiport"
	"server-api/internal/server/queuer"
	"server-api/internal/server/userport"
	"server-api/internal/telemetry"
	"server-api/shared/lang"
)

func initialize(cnf Param) error {
	// 加载配置
	if err := global.ParseConfig(cnf.ConfigFilename); nil != err {
		return fmt.Errorf("parser config file failed: %w", err)
	}

	// 初始化日志
	if err := global.InitLogger(cnf.LogCategory()); err != nil {
		return fmt.Errorf("init logger failed: %w", err)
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
	if err := initialize(cnf); nil != err {
		return fmt.Errorf("initialize failed: %w", err)
	}

	ctx := context.Background()

	// 平台设施迁移注册（模块迁移已由清单 RegisterAll 登记；audit 表随启动态
	// 配置门控——enabled=false（缺省）不登记不建表）
	registerPlatformMigrations()

	// 初始化数据（迁移：分布式所有权，auto_migrate 门控）
	if err := global.MigrateData(); err != nil {
		return fmt.Errorf("migrate data failed: %w", err)
	}

	// 执行模块启动钩子（经装配清单登记，如 account 管理员种子）
	for _, hook := range registry.BootHooks() {
		if err := hook(ctx); err != nil {
			return fmt.Errorf("boot hook failed: %w", err)
		}
	}

	// 初始化语言包
	if err := lang.Init(ctx); nil != err {
		return xerror.Wrap(err, "lang init failed")
	}

	// 注册 apps
	apps := app.NewManager(
		app.WithLogger(global.Log),
	)

	// 注册 配置文件监听器
	if global.Config().App.WatchConfigEnabled {
		slog.Debug("watch config file charge enabled")
		localname, _ := global.GetConfigFilename(cnf.ConfigFilename)
		apps.Register(watcher.NewFileServer(ctx, localname, func(ev fsnotify.Event) error {
			// 配置文件被修改/替换，则更新全局配置。
			// 原子保存表现为 Write 或 Create（rename 落位），两者都触发重载
			if ev.Op.Has(fsnotify.Write) || ev.Op.Has(fsnotify.Create) {
				return global.ParseConfig(cnf.ConfigFilename)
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

	// 无论 Run 成败，都释放已注册的基础设施资源（Redis/Cache/DB/Producer 等），LIFO 顺序
	releaseCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := global.Release(releaseCtx); err != nil {
		slog.Error("global release failed", "err", err)
	}
	return runErr
}
