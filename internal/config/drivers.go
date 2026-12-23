package config

import "strings"

// EnabledDrivers 汇总配置声明的持久化连接驱动集合（[data.persistent.connects]
// 各连接的 type 取值）：取值归一化（去空白、小写）后入集，未填 type 的连接
// 不计，值恒 true。方言专属测试的门控以「配置是否声明该驱动」为准——声明即
// 开启，不做连通性探测。
func (c *ProjectConfig) EnabledDrivers() map[string]bool {
	drivers := make(map[string]bool)
	for _, conn := range c.Data.Persistent.Connects {
		if name := normalizeDriverName(conn.Driver); name != "" {
			drivers[name] = true
		}
	}
	return drivers
}

// HasDriver 判定配置是否声明了指定驱动的持久化连接（两侧取值同归一化口径）。
func (c *ProjectConfig) HasDriver(driver string) bool {
	return c.EnabledDrivers()[normalizeDriverName(driver)]
}

// TestConfigDrivers 以测试档位加载给定主文件，返回其中声明的持久化驱动集合。
// 纯查询：不落全局配置、不读进程环境变量；主文件路径由调用方传入——配置路径
// 的目录布局归调用方（testhelper 的查找器）所有，本包不内置项目布局。
func TestConfigDrivers(mainFiles []string) (map[string]bool, error) {
	loaded, err := Load(mainFiles, LoadOptions{
		StartupEnv:    ResolveStartupEnv("test", "", ""),
		DisableDotenv: true,
	})
	if err != nil {
		return nil, err
	}
	return loaded.Config.EnabledDrivers(), nil
}

// normalizeDriverName 驱动名的统一比对口径：去空白、小写（配置里的 type 是
// 人工维护值，历史测试代码按大小写不敏感匹配 postgres）。
func normalizeDriverName(driver string) string {
	return strings.ToLower(strings.TrimSpace(driver))
}
