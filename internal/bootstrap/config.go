package bootstrap

import (
	"fmt"
	"strings"
)

type Param struct {
	ConfigFilename  string
	RegisterServers []ServerType

	// ConfigPubKey 远程配置验签公钥（-conf-pubkey 原值）：ed25519 公钥文件
	// 路径，PEM 或 base64 裸 32 字节；空 = 不验签（解析时告警）。
	ConfigPubKey string

	// AllowHTTPConfig 显式放行明文 http 远程配置（-conf-allow-http）：缺省
	// 仅 https；放行后解析仍告警——明文链路上的配置与签名可被整体替换。
	AllowHTTPConfig bool

	// Env 启动期环境标识（-env 原值）：命中时覆盖配置文件 [app].env（先于
	// 校验，出厂密钥拦截等按最终环境判定），并决定叠加的环境覆盖层档位。
	// 空值 = 未提供，档位跟随配置文件推导。
	Env string

	// EnvFile .env 文件路径（-env-file 原值）：配置里 ${VAR} 变量引用的回退
	// 变量源。空 = 首个主文件同目录的 .env，文件不存在按未提供处理。
	EnvFile string

	// Mode 运行形态（-mode 原值，如 all / admin / worker / cronjob）：决定本
	// 进程执行哪些形态作用域启动钩子（映射见 modeScopes）；空值与未知形态
	// 都不执行。一次性命令路径不读它（不跑启动钩子）。
	Mode string

	CMDParam *CMDBootParam
}

// MainConfigFiles 主配置文件清单：-conf 原值按逗号切分、去首尾空白并丢弃
// 空白项；全空（含未配置）返回单元素空串——空串由 GetConfigFilename 解析
// 缺省路径 storage/config/config.toml。
func (m Param) MainConfigFiles() []string {
	parts := strings.Split(m.ConfigFilename, ",")
	files := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			files = append(files, part)
		}
	}
	if len(files) == 0 {
		return []string{""}
	}
	return files
}

func (m Param) LogCategory() string {
	if len(m.RegisterServers) > 1 {
		return "all"
	}
	if m.CMDParam != nil {
		return "command"
	}

	if len(m.RegisterServers) == 0 {
		// 无运行形态（纯命令入口等）：类别缺省归 command（日志子目录隔离）
		return "command"
	}

	switch m.RegisterServers[0] {
	case InitServerTypeUser:
		return "user"
	case InitServerTypeAdmin:
		return "admin"
	case InitServerTypeOpenAPI:
		return "openapi"
	case InitServerTypeCronjob:
		return "cronjob"
	case InitServerTypeConsumer:
		return "consumer"
	default:
		return "default"
	}
}

type ServerType int

const (
	InitServerTypeUser ServerType = iota
	InitServerTypeAdmin
	InitServerTypeOpenAPI
	InitServerTypeCronjob
	InitServerTypeConsumer
)

type CMDBootParam struct {
	Name    string
	Timeout int
	Args    []string
}

type FlagSlice []string

func (f *FlagSlice) String() string {
	return fmt.Sprintf("%v", []string(*f))
}

func (f *FlagSlice) Set(value string) error {
	*f = append(*f, value)
	return nil
}
