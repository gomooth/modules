package global

import (
	"log"
	"os"

	"server-api/internal/config"
)

// GetConfigFilename 解析配置文件落盘路径（支持远程 URL 与 example 自动复制）。
func GetConfigFilename(filename string) (string, error) {
	return config.GetConfigFilename(filename)
}

// Config 返回当前生效配置（原子读取；热重载安全）。
func Config() *config.ProjectConfig {
	return config.Current()
}

// ParseConfig 解析配置并原子替换当前生效配置。返回解析告警，输出时机归
// 调用方——启动期须在日志初始化之后（解析先于日志初始化，直接输出只到
// 标准错误流、进不了文件日志）。
func ParseConfig(filename string) ([]config.Warning, error) {
	localFilename, err := config.GetConfigFilename(filename)
	if err != nil {
		return nil, err
	}

	bs, err := os.ReadFile(localFilename)
	if nil != err {
		return nil, err
	}
	cnf, warnings, err := config.ParseConfig(bs)
	if err != nil {
		return nil, err
	}

	config.Swap(cnf)

	// 清理文件
	c := config.Current()
	if c.App.ClearExampleFile {
		config.ClearConfigExampleFile()
	}
	if c.App.ClearConfigFile {
		if c.App.WatchConfigEnabled {
			log.Println("set clear config file, but enabled watch it, skip delete")
			return warnings, nil
		}
		_ = os.Remove(localFilename)
	}
	return warnings, nil
}

type AppBuildParam struct {
	Version   string // 版本号
	BuildTime string // 构建时间
	GitCommit string // git 提交哈希
}
