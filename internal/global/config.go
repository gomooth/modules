package global

import (
	"server-api/internal/config"
)

// GetConfigFilename 解析配置文件落盘路径（支持远程 URL，返回远程源实例供
// 运行期拉取；缺省路径缺 config.toml 时报错并指明起步操作）。告警输出时机
// 归调用方——启动期须在日志初始化之后。
func GetConfigFilename(filename string, opts config.RemoteOptions) (string, *config.Remote, []config.Warning, error) {
	return config.GetConfigFilename(filename, opts)
}

// Config 返回当前生效配置（原子读取；热重载安全）。
func Config() *config.ProjectConfig {
	return config.Current()
}

// LoadConfig 加载配置（多主文件依序合并、按启动期环境标识叠加同名覆盖层，
// 变量引用展开）并原子替换当前生效配置。mainFiles 须为调用方解析好的本地
// 落盘路径（远程 URL 与缺省路径由调用方经 GetConfigFilename 先行解析）。
// 返回加载结果：告警输出时机归调用方——启动期须在日志初始化之后（解析先于
// 日志初始化，直接输出只到标准错误流、进不了文件日志）；Files 为实际读取
// 的文件集合（主文件、环境覆盖层与 .env，绝对路径、按加载序），Watch 为
// 热重载的监听集合（Files 之外含启动时缺席的 .env 与当前档位覆盖层）。
func LoadConfig(mainFiles []string, opts config.LoadOptions) (*config.Loaded, error) {
	loaded, err := config.Load(mainFiles, opts)
	if err != nil {
		return nil, err
	}

	config.Swap(loaded.Config)
	return loaded, nil
}

// ParseConfig 解析单份配置并原子替换当前生效配置（LoadConfig 的薄包装：
// 单主文件、不注入启动期环境标识）。返回解析告警，输出时机归调用方——
// 启动期须在日志初始化之后（解析先于日志初始化，直接输出只到标准错误流、
// 进不了文件日志）。
func ParseConfig(filename string) ([]config.Warning, error) {
	loaded, err := LoadConfig([]string{filename}, config.LoadOptions{})
	if err != nil {
		return nil, err
	}
	return loaded.Warnings, nil
}

type AppBuildParam struct {
	Version   string // 版本号
	BuildTime string // 构建时间
	GitCommit string // git 提交哈希
}
