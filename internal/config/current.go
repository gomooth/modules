package config

import "sync/atomic"

// current 保存当前生效配置。热重载通过 Swap 原子整体替换，
// 读端经 Current() 取指针并发安全。
var current atomic.Pointer[ProjectConfig]

func init() {
	// 预置零值：Load/Swap 之前 Current() 也返回非 nil，读方无需判空
	current.Store(&ProjectConfig{})
}

// Current 返回当前生效配置（原子读取；解析前为零值）。
func Current() *ProjectConfig {
	return current.Load()
}

// Swap 原子替换当前生效配置。
func Swap(c *ProjectConfig) {
	current.Store(c)
}
