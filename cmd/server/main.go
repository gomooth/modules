package main

import (
	"flag"
	"fmt"
	"log"
	"log/slog"
	"os"
	"runtime/debug"
	"sync"

	"server-api/internal/bootstrap"
	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/internal/server/queuer"
	"server-api/modules"
	healthapi "server-api/shared/health/api"
)

var (
	version   = "unknown" // 版本号
	buildTime = "unknown" // 构建时间
	gitCommit = "unknown" // Git提交哈希
)

var (
	flagVersion bool

	flagConf, flagMode string

	flagConfPubKey    string
	flagConfAllowHTTP bool

	flagEnv, flagEnvFile string

	flagCMDName    string
	flagCMDTimeout int
	flagCMDArgs    bootstrap.FlagSlice
)

// flagsOnce 旗标登记幂等兜底：守护测试直接登记时重复注册会 panic（flag
// redefined），同进程复跑同样触发——登记只做一次。
var flagsOnce sync.Once

// registerFlags 登记全部命令旗标（-h 帮助文案的单一来源）：与解析分离，
// 供守护测试直接登记后对拍文案与默认值。
func registerFlags() {
	flagsOnce.Do(func() {
		flag.BoolVar(&flagVersion, "version", false, "show version")

		flag.StringVar(&flagConf, "conf", "", "config path(s), comma-separated; support remote url; empty = storage/config/config.toml")
		flag.StringVar(&flagConfPubKey, "conf-pubkey", "", "ed25519 public key file for remote config signature verification (PEM or base64)")
		flag.BoolVar(&flagConfAllowHTTP, "conf-allow-http", false, "allow http:// remote config (insecure, warns)")
		flag.StringVar(&flagMode, "mode", registry.ModeAll, "server mode: all, user, admin, openapi, cronjob/cron/job, consumer, worker, cmd/command")
		flag.StringVar(&flagEnv, "env", "", envFlagUsage)
		flag.StringVar(&flagEnvFile, "env-file", "", "dotenv file for variable references (default: .env next to the first config file)")

		// cmd 参数解析
		flag.StringVar(&flagCMDName, "cmd.name", "", "command task name, only support `cmd` mode")
		flag.IntVar(&flagCMDTimeout, "cmd.timeout", 0, "command task run timeout, second")
		flag.Var(&flagCMDArgs, "cmd.args", "command task run args. default use `:` split key and value, e.g., `-cmd.args=ver:v1.1028` is key=`ver`, value=`v1.1028`")
	})
}

// envFlagUsage `-env` 旗标帮助文案：合法取值手抄为分组形态，须与
// config.KnownEnvValues 对拍（守护测试 TestEnvFlagHelpListsKnownEnvs）。
const envFlagUsage = "startup environment id, overrides [app].env (legal: prod/production, local/localhost, test/qa)"

func step() {
	registerFlags()

	flag.Usage = func() {
		_, _ = fmt.Fprintf(os.Stderr, "Usage: %s [OPTIONS]\n", os.Args[0])
		_, _ = fmt.Fprint(os.Stderr, "OPTIONS:\n")
		flag.PrintDefaults()
	}

	flag.Parse()
}

// @title server API
// @version 1.0
// @description 接口文档.

func main() {
	// 启动期 panic 兜底（best-effort）：装配/迁移/启动钩子等 panic 时尽量
	// 经 slog 落一条文件日志（InitLogger 之后的 panic 可达——slog default
	// 已被指向文件日志；更早的仍仅 stderr——部署侧收 stderr 兜底）再以
	// 非零码退出，替代裸 panic 的纯 stderr 形态
	defer func() {
		if r := recover(); r != nil {
			slog.Error("boot panic", "panic", r, "stack", string(debug.Stack()))
			os.Exit(1)
		}
	}()

	step()

	global.BuildParam = global.AppBuildParam{
		Version:   version,
		BuildTime: buildTime,
		GitCommit: gitCommit,
	}
	if flagVersion {
		fmt.Printf("Version: %s\n", version)
		fmt.Printf("Build at: %s\n", buildTime)
		fmt.Printf("Git commit: %s\n", gitCommit)
		fmt.Println("\nThank you for your use.")
		os.Exit(0)
	}

	log.Println("launcher starting...")
	log.Printf("launcher flags: conf=%s, mode=%s\n", flagConf, flagMode)

	cnf := bootstrap.Param{
		ConfigFilename:  flagConf,
		ConfigPubKey:    flagConfPubKey,
		AllowHTTPConfig: flagConfAllowHTTP,
		Env:             flagEnv,
		EnvFile:         flagEnvFile,
		Mode:            flagMode,
		RegisterServers: make([]bootstrap.ServerType, 0, 4),
	}

	// 装配清单：登记各模块的面/任务/命令/消费者（含 cmd 模式的命令注册）
	modules.RegisterAll()

	// 模块名交给配置解析：[modules.<名>] 段名无对应模块即告警。须先于首次
	// 解析配置（命令形态与服务形态共用同一解析入口，热重载同样生效）
	config.RegisterModuleNames(modules.ConfigSectionNames())

	// 端口探针（三端口统一在装配层登记，不进 modules 清单——清单归 mooth 独占
	// 生成；user/admin 用全量 Register（探针 + /storage 静态），openapi 机器面
	// 用 RegisterProbes 子集（无静态））
	registry.RegisterRoutes(registry.PortUser, healthapi.Register)
	registry.RegisterRoutes(registry.PortAdmin, healthapi.Register)
	registry.RegisterRoutes(registry.PortOpenAPI, healthapi.RegisterProbes)

	// 平台级命令（失败闭环 failed:list/replay/mark：消费运行器域自带；
	// 不进 modules 清单——模块清单归 mooth 独占生成）
	queuer.RegisterCommands()

	// command 命令
	if flagMode == registry.ModeCmd || flagMode == registry.ModeCommand {
		cnf.CMDParam = &bootstrap.CMDBootParam{
			Name:    flagCMDName,
			Timeout: flagCMDTimeout,
			Args:    flagCMDArgs,
		}
		if err := bootstrap.Command(cnf); err != nil {
			log.Fatalf("boot command cmd failed: %v\n", err)
		}
		return
	}

	// 形态名取 registry.Mode* 常量（钩子作用域的映射在 internal/bootstrap/mode.go，
	// 两处共用同一组常量）
	switch flagMode {
	case registry.ModeAll:
		cnf.RegisterServers = append(
			cnf.RegisterServers,
			bootstrap.InitServerTypeUser,
			bootstrap.InitServerTypeAdmin,
			bootstrap.InitServerTypeOpenAPI,
			bootstrap.InitServerTypeCronjob,
			bootstrap.InitServerTypeConsumer,
		)
	case registry.ModeUser:
		cnf.RegisterServers = append(cnf.RegisterServers, bootstrap.InitServerTypeUser)
	case registry.ModeAdmin:
		cnf.RegisterServers = append(cnf.RegisterServers, bootstrap.InitServerTypeAdmin)
	case registry.ModeOpenAPI:
		cnf.RegisterServers = append(cnf.RegisterServers, bootstrap.InitServerTypeOpenAPI)
	case registry.ModeCron, registry.ModeJob, registry.ModeCronjob:
		cnf.RegisterServers = append(cnf.RegisterServers, bootstrap.InitServerTypeCronjob)
	case registry.ModeConsumer:
		cnf.RegisterServers = append(cnf.RegisterServers, bootstrap.InitServerTypeConsumer)
	case registry.ModeWorker:
		// 定时任务 + 消息消费的组合形态（后台 worker 进程：与端口进程分进程
		// 部署，同一镜像）
		cnf.RegisterServers = append(
			cnf.RegisterServers,
			bootstrap.InitServerTypeCronjob,
			bootstrap.InitServerTypeConsumer,
		)
	default:
		log.Fatalf("boot failed: mode err. is %s\n", flagMode)
	}

	if err := bootstrap.Boot(cnf); err != nil {
		log.Fatalf("boot failed: %v\n", err)
	}
}
