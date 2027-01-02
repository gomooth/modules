package testhelper

import (
	"os"
	"path/filepath"
)

// ConfigFinder 定义查找配置文件的接口
type ConfigFinder interface {
	Find() (string, error)
}

// EnvConfigFinder 从环境变量查找配置文件
type envConfigFinder struct{}

func (f *envConfigFinder) Find() (string, error) {
	if envPath := os.Getenv("TEST_CONFIG_PATH"); envPath != "" {
		if _, err := os.Stat(envPath); err == nil {
			return envPath, nil
		}
	}
	return "", os.ErrNotExist
}

// GoModConfigFinder 相对于go.mod（项目根目录）查找配置文件
type goModConfigFinder struct{}

func (f *goModConfigFinder) Find() (string, error) {
	projectRoot, err := findProjectRoot()
	if err != nil {
		return "", err
	}

	// 相对于项目根目录的常见配置位置
	configPaths := []string{
		filepath.Join(projectRoot, "storage/config/config.toml"),
		filepath.Join(projectRoot, "config/config.toml"),
		filepath.Join(projectRoot, "testdata/config.toml"),
	}

	for _, path := range configPaths {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}

	return "", os.ErrNotExist
}

// CompositeConfigFinder 按顺序尝试多个查找器
type compositeConfigFinder struct {
	finders []ConfigFinder
}

func (f *compositeConfigFinder) Find() (string, error) {
	for _, finder := range f.finders {
		if path, err := finder.Find(); err == nil {
			return path, nil
		}
	}
	return "", os.ErrNotExist
}

// NewDefaultConfigFinder 创建默认的配置查找器
// 搜索顺序：
// 1. 环境变量 (TEST_CONFIG_PATH)
// 2. 项目根目录 (基于go.mod)
//
// 不设「测试文件相对路径」兜底：go test 的 cwd 恒为包目录、go.mod 恒可上溯，第二顺位
// 已覆盖它能命中的一切；且本仓构建与测试统一 -trimpath，源码文件路径是模块相对路径，
// runtime.Caller 推不出文件系统位置。
func NewDefaultConfigFinder() ConfigFinder {
	return &compositeConfigFinder{
		finders: []ConfigFinder{
			&envConfigFinder{},   // 最高优先级：显式环境变量
			&goModConfigFinder{}, // 基于项目目录（最可靠）
		},
	}
}
