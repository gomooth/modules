package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/gomooth/framework/app"
	"github.com/gomooth/xerror"

	"server-api/internal/bootstrap/internal/watcher"
	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/logger"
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

// initialize 启动期加载配置并初始化平台设施；除加载结果外一并返回本次的
// 加载入参——热重载须用同一份 LoadOptions 重跑加载链（覆盖层档位、.env
// 路径重载前后一致，否则重载会按不同档位叠层或回退默认 .env 路径）。
func initialize(cnf Param, mainFiles []string) (*config.Loaded, config.LoadOptions, error) {
	// 启动期环境标识三级解析（旗标 > <前缀>_APP_ENV 环境变量 > 配置文件）：
	// 第三参传空串——配置文件里的 [app].env 由 Load 内部推导
	startupEnv := config.ResolveStartupEnv(cnf.Env, os.Getenv(config.EnvKey(config.EnvSuffixAppEnv)), "")

	opts := config.LoadOptions{
		StartupEnv: startupEnv,
		EnvFile:    cnf.EnvFile,
	}

	// 加载配置（mainFiles 由调用方一次解析：远程 URL 已下载落盘、显式
	// 本地路径快速返回——此处不再二次解析）
	loaded, err := global.LoadConfig(mainFiles, opts)
	if nil != err {
		return nil, opts, fmt.Errorf("parser config file failed: %w", err)
	}

	// 初始化日志
	if err := global.InitLogger(cnf.LogCategory()); err != nil {
		return nil, opts, fmt.Errorf("init logger failed: %w", err)
	}

	// 配置告警在日志器就位后输出——解析先于日志初始化，直接输出只到标准
	// 错误流、进不了文件日志
	config.LogWarnings(loaded.Warnings)

	// 初始化 ID 生成器（配置越界启动即报；多实例部署须各配不同
	// idgen_worker_id——见 docs/configuration.md）
	if err := global.InitIDGen(global.Config().App.IDGenWorkerID); err != nil {
		return nil, opts, fmt.Errorf("init idgen failed: %w", err)
	}

	// 初始化凭证加密（[app].encryption_key；留空 = 不启用，非法密钥启动即报）
	if err := secrets.Init(global.Config().App.EncryptionKey); err != nil {
		return nil, opts, fmt.Errorf("init secrets failed: %w", err)
	}

	// 初始化链路追踪（DB 之前：gorm/redis 的 span 插件需 provider 先就位；
	// 配置未开时零副作用）。上报日志的资源属性（service.version /
	// app.run_mode）须在 Init 之前注入
	telemetry.SetLogResource(global.BuildParam.Version, cnf.LogCategory())
	if err := telemetry.Init(); err != nil {
		return nil, opts, fmt.Errorf("init trace failed: %w", err)
	}

	// Release 注册先于 InitDataBase（LIFO）：DB/Redis 先关，trace flush 收尾
	global.RegisterRelease(telemetry.Shutdown)
	attachShipHandler()

	// 初始化db
	if err := global.InitDataBase(); err != nil {
		return nil, opts, fmt.Errorf("init db connect failed: %w", err)
	}

	return loaded, opts, nil
}

// attachShipHandler 把日志管道的桥接 handler 挂进日志器扇出槽（管道未建
// 为 nil，无操作）；停机按 Release LIFO 先摘槽、再由 telemetry.Shutdown
// flush 尾批。
func attachShipHandler() {
	logger.SetShipHandler(telemetry.ShipHandler())
	global.RegisterRelease(func(context.Context) error { logger.SetShipHandler(nil); return nil })
}

// resolveMainConfigFiles 一次性解析主文件清单的落盘路径（Boot 与 Command 共用
// 入口）：远程 URL 仅此下载一次（条件拉取、验签、原子落盘），后续 initialize/
// watcher/热重载统一走本地路径——重载读本地文件，不触发远程重下载（回调若用
// 原始 URL 会形成「事件→重下载→rename→新事件」循环）。远程源选项（验签公钥、
// http 放行）取装配层旗标原值。远程 URL 至多一个，多个解析报错。返回至多一个
// 远程源实例供运行期拉取（nil = 全本地路径）。远程源告警（明文 http 放行、
// 验签关闭）返回给调用方，延后到日志器就位再输出——解析先于日志初始化。
func resolveMainConfigFiles(cnf Param) (localnames []string, remote *config.Remote, warnings []config.Warning, err error) {
	// 远程选项取装配层旗标原值（公钥空 = 不验签、http 缺省不放行）；本地路径
	// 不受这两项影响（公钥非零时仅出 ignored 告警）
	opts := config.RemoteOptions{AllowHTTP: cnf.AllowHTTPConfig, PubKey: cnf.ConfigPubKey}
	for _, name := range cnf.MainConfigFiles() {
		localname, r, w, err := global.GetConfigFilename(name, opts)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("resolve config file failed: %w", err)
		}
		if r != nil {
			if remote != nil {
				r.Close()
				remote.Close()
				return nil, nil, nil, xerror.New("-conf 多值中至多一个远程 URL，多个解析报错")
			}
			remote = r
		}
		localnames = append(localnames, localname)
		warnings = append(warnings, w...)
	}
	return localnames, remote, warnings, nil
}

func Boot(cnf Param) error {
	localnames, remote, remoteWarnings, err := resolveMainConfigFiles(cnf)
	if err != nil {
		return err
	}
	// 远程源归 Boot 所有：首拉已建空闲连接，无论后面走到哪（启动失败早退、
	// 轮询关闭、正常停机）返回前都释放。轮询器停机也会 Close，两者幂等共存
	if remote != nil {
		defer remote.Close()
	}

	loaded, opts, err := initialize(cnf, localnames)
	if nil != err {
		return fmt.Errorf("initialize failed: %w", err)
	}
	config.LogWarnings(remoteWarnings)

	ctx := context.Background()

	// 平台设施迁移注册（模块迁移已由清单 RegisterAll 登记；audit 表随启动态
	// 配置门控——登记恒发生，enabled=false（缺省）经跳过哨兵不建表）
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

	// 远程源的运行期更新感知——轮询器：按 [app].config_poll_interval 周期拉取，
	// 拉到新内容才重载（无变化不进重载链），拉取失败保留旧配置、连续失败升级
	// error；停机时释放远程源空闲连接。间隔置 0 关闭轮询（只剩 SIGHUP 手动
	// 触发）；本地路径无远程源，不登记
	if remote != nil {
		if interval := global.Config().ConfigPollIntervalOrDefault(); interval > 0 {
			apps.Register(newRemotePoller(remote, localnames, opts, interval, nil))
		} else {
			slog.Info("remote config poll disabled", "url", remote.URL())
		}
	}

	// SIGHUP 手动触发一次重载（无条件登记）：本地源直接重读文件；远程源先
	// 拉取，Pull 成功即无条件重载（无变化由重载链静默吸收），拉取出错只记
	// 日志。重载入参与启动共用同一份 opts
	reload := func() error { return reloadConfig(localnames, opts) }
	sighupReload, desc := reload, "local"
	if remote != nil {
		sighupReload, desc = newRemoteSIGHUPReload(remote, reload), "remote"
	}
	apps.Register(newSIGHUPApp(sighupReload, desc))

	// 注册 配置文件监听器：监听加载链给出的监听集合（loaded.Watch——主文件、
	// 实际加载的覆盖层与 .env，外加启动时缺席的 .env 与当前档位覆盖层：运行
	// 期才创建的同样触发重载；绝对路径），集合内任一文件的变更都重跑整条
	// 加载链（主文件清单 localnames 为链根，覆盖层与 .env 由加载链重新推导），
	// 入参与启动共用同一份 opts
	if global.Config().App.WatchConfigEnabled {
		slog.Debug("watch config file charge enabled")
		apps.Register(watcher.NewFileServer(ctx, loaded.Watch, func(ev fsnotify.Event) error {
			// 配置文件被修改/替换，则更新全局配置。
			// 原子保存表现为 Write 或 Create（rename 落位），两者都触发重载
			if ev.Op.Has(fsnotify.Write) || ev.Op.Has(fsnotify.Create) {
				return reloadConfig(localnames, opts)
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

// newRemoteSIGHUPReload 远程源的 SIGHUP 重载闭包：先拉取，Pull 成功即无条件
// 重载、失败原样返回错误（信号处理方只记日志）。不看拉取的变更标志——手动
// 触发是两条恢复通道的入口：watch 关闭时运维改完本地覆盖层/.env 的唯一生效
// 通道；拉取落盘成功而重载失败后（磁盘=新、运行=旧）的免重启恢复通道。无
// 变化由重载链的深度比较静默吸收（不 Swap、不输出完成日志，告警仍输出）。
func newRemoteSIGHUPReload(remote *config.Remote, reload func() error) func() error {
	return func() error {
		// 手动触发无请求链路 ctx：拉取仅受 HTTP 客户端自身的超时约束
		if _, err := remote.Pull(context.Background()); err != nil {
			return err
		}
		return reload()
	}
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

// reloadMu 串行化重载链：watcher（fsnotify goroutine）、远程轮询器与 SIGHUP
// 处理器三个入口可能同时进入——Swap 本身原子，不串行化时状态仍正确，但两个
// 入口同时看到「候选 ≠ 当前」会各自 Swap 一次、「config reloaded」与告警双发。
// 串行后后到者重新读当前生效配置，看到候选与当前一致，走无变化静默路径。
var reloadMu sync.Mutex

// reloadConfig 热重载：以启动时的同一份入参重跑整条加载链（主文件叠加
// 覆盖层、变量引用展开、校验），候选配置整体替换生效配置。候选与当前生效
// 配置深度相等（无变化）时静默返回：不 Swap、不输出重载完成日志（告警仍
// 照常输出——只产生告警的落盘变化不得无人看见），轮询器与 watcher 双触发
// 同一份内容时只出一条重载日志。不可热重载段（构造期定型——端口监听/
// isolation 前缀/会话键空间/链路装配/基础设施连接，清单见
// config.DiffUnhotReloadable）发生变更时拒绝本次重载且不 Swap——半新半旧
// 形态无告警是最险的：看似生效实则旧值仍在跑（app.env 翻转实时改变
// Env().IsProd() 判定而 gin mode 已定型）；拒绝按当前生效配置逐次重新判定，
// 不残留上次的拒绝状态。解析失败原样返回错误，同样不换配置。
func reloadConfig(mainFiles []string, opts config.LoadOptions) error {
	reloadMu.Lock()
	defer reloadMu.Unlock()

	old := config.Current()
	loaded, err := config.Load(mainFiles, opts)
	if err != nil {
		return err
	}
	if reflect.DeepEqual(old, loaded.Config) {
		// 无变化静默只免 Swap 与完成日志，告警照常输出
		config.LogWarnings(loaded.Warnings)
		return nil
	}
	if changed := config.DiffUnhotReloadable(old, loaded.Config); len(changed) > 0 {
		slog.Error("config reload rejected: changed fields require restart", "fields", strings.Join(changed, ", "))
		return nil
	}
	config.Swap(loaded.Config)
	config.LogWarnings(loaded.Warnings)
	slog.Info("config reloaded")
	return nil
}
