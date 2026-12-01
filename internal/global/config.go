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

// ParseConfig 解析配置并原子替换当前生效配置。
func ParseConfig(filename string) error {
	localFilename, err := config.GetConfigFilename(filename)
	if err != nil {
		return err
	}

	bs, err := os.ReadFile(localFilename)
	if nil != err {
		return err
	}
	cnf, err := config.ParseConfig(bs)
	if err != nil {
		return err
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
			return nil
		}
		_ = os.Remove(localFilename)
	}
	return nil
}

type AppBuildParam struct {
	Version   string // 版本号
	BuildTime string // 构建时间
	GitCommit string // git 提交哈希
}
