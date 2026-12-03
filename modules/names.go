package modules

import (
	"path"
	"reflect"
	"sort"
)

// ConfigSectionNames 装配清单内全部模块的私有配置段名（[modules.<name>] 的
// <name>，字母序）。段名约定 = 模块包目录名，由清单实例的类型所在包路径
// 派生——清单文件由脚手架独占维护，此处不另抄一份名单。
func ConfigSectionNames() []string {
	names := make([]string, 0, len(all))
	for _, m := range all {
		t := reflect.TypeOf(m)
		for t != nil && t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t == nil || t.PkgPath() == "" {
			continue
		}
		names = append(names, path.Base(t.PkgPath()))
	}
	sort.Strings(names)
	return names
}
