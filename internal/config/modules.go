package config

import (
	"sort"
	"sync/atomic"
)

// registeredModules 装配清单内的模块名集合（[modules.<name>] 段名的合法
// 值域）。nil = 未登记（无装配清单），此时不核对段名；热重载与首次解析
// 并发读，经原子指针发布、读侧只取快照。
var registeredModules atomic.Pointer[map[string]struct{}]

// RegisterModuleNames 登记装配清单内的模块名，供解析时核对 [modules.<name>]
// 段。由装配入口在模块 Register 之后、首次解析配置之前调用——命令形态、
// 各服务形态与热重载共用同一解析入口，登记一次全程生效。后一次覆盖前一次。
func RegisterModuleNames(names []string) {
	set := make(map[string]struct{}, len(names))
	for _, name := range names {
		set[name] = struct{}{}
	}
	registeredModules.Store(&set)
}

// unknownModules 返回配置里无对应模块的 [modules.<name>] 段名（字母序）；
// 未登记模块名时返回 nil（不核对）。
func unknownModules(cfg *ProjectConfig) []string {
	registered := registeredModules.Load()
	if registered == nil {
		return nil
	}

	var unknown []string
	for name := range cfg.Modules {
		if _, ok := (*registered)[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	sort.Strings(unknown)
	return unknown
}

// unknownModuleWarnings 段名无对应模块（拼错或模块未安装）即告警：段内键
// 进了 Extras 也无人读取，空表没有未解码键，故按解析后的段名集合核对。
// 返回告警供调用方输出；无此类段名返回 nil。
func unknownModuleWarnings(cfg *ProjectConfig) []Warning {
	unknown := unknownModules(cfg)
	if len(unknown) == 0 {
		return nil
	}
	return []Warning{{Message: "[modules.<name>] sections match no registered module (misspelled or module not installed)", Keys: unknown}}
}
