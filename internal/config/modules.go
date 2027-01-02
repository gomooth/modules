package config

import (
	"bytes"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/BurntSushi/toml"
	"github.com/gomooth/xerror"
)

// registeredModules 装配清单内的模块名集合（[modules.<name>] 段名的合法
// 值域之一）。nil = 未登记（无装配清单），清单这半边不参与段名核对；登记
// 为空集（非 nil）则是显式「无模块」，所有段名都无对应模块。热重载与首次
// 解析并发读，经原子指针发布、读侧只取快照。
var registeredModules atomic.Pointer[map[string]struct{}]

// registeredConfigs 模块名 → 模块声明的私有配置结构体类型（RegisterModuleConfig
// 登记，登记即计入段名核对的合法值域）。nil = 无登记。模块 Register 相位
// 写入（启动期），热重载与首次解析并发读，经原子指针发布、读侧只取快照——
// 与 registeredModules 同款。
var registeredConfigs atomic.Pointer[map[string]reflect.Type]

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

// platformModuleKeys ModuleConfig 显式承接的平台级键（键名 → 承接字段名）：
// 这些键由 ModuleConfig 的对应字段消费，模块配置结构体不得声明——登记期
// 拒绝（RegisterModuleConfig）、段级解码前剔除（decodeModuleConfigs）。
var platformModuleKeys = []struct {
	Key   string
	Field string
}{
	{"db_connect", "DBConnect"},
	{"redis_connect", "RedisConnect"},
}

// RegisterModuleConfig 登记模块的私有配置结构体 T：此后 [modules.<name>] 段
// 解码到 T（读侧见 Module），段名核对也将其计入合法值域——与 RegisterModuleNames
// 的清单并存。由模块在 Register 相位调用，声明错误在启动期即炸，不等配置
// 解析才暴露：空模块名、T 非 struct、T 声明了平台级键（db_connect、
// redis_connect，均由 ModuleConfig 对应字段承接，模块结构体不得声明）、
// 同名换类型重登记均 panic；同名同类型重登记幂等（进程内重复 Register、
// 测试 -count=2 的场景）。写侧 copy-on-write 换表，读侧经 declaredModuleConfig
// 无锁取快照。
func RegisterModuleConfig[T any](name string) {
	typ := reflect.TypeOf((*T)(nil)).Elem()
	if name == "" {
		panic(fmt.Sprintf("config: 模块配置结构体登记名为空（模块名 = 段名，不得为空；类型 %s）", typ))
	}
	if typ.Kind() != reflect.Struct {
		panic(fmt.Sprintf("config: 模块 %q 的配置类型 %s 不是 struct", name, typ))
	}
	for _, pk := range platformModuleKeys {
		if path, ok := platformKeyField(typ, pk.Key); ok {
			panic(fmt.Sprintf("config: 模块 %q 的配置结构体声明了平台级键 %s（字段 %s）——该键由 ModuleConfig.%s 承接，模块结构体不得声明", name, pk.Key, path, pk.Field))
		}
	}

	for {
		old := registeredConfigs.Load()
		if prev, ok := snapshotMap(old)[name]; ok {
			if prev == typ {
				return // 同类型重登记：幂等，不换表
			}
			panic(fmt.Sprintf("config: 模块 %q 重复登记配置结构体且类型不同（%s → %s）", name, prev, typ))
		}
		src := snapshotMap(old)
		next := make(map[string]reflect.Type, len(src)+1)
		for k, v := range src {
			next[k] = v
		}
		next[name] = typ
		if registeredConfigs.CompareAndSwap(old, &next) {
			return
		}
	}
}

// platformKeyField 找出会把平台级键 key 承接进自己的字段的路径（匿名嵌入
// 展平，路径以点号连接，如 embedded.DBConnect）；无则 ok=false。字段枚举与
// 承接名解析都和解析器同口径：toml tag 名优先，无 tag 按字段名大小写不敏感
// 兜底（解析器不做去下划线归一，无下划线的 DBConnect 字段承接不到该键、
// 不在拒之列）；匿名（含指针）嵌入结构体广度优先展平进外层字段集——经
// 嵌入间接声明同样拦在登记期。展平后一律按字段名判定承接：嵌入字段的
// 类型名从不作为键参与匹配（解析器同款），类型名恰为 DB_Connect 的匿名
// 嵌入承接不到该键、不在拒之列。
func platformKeyField(typ reflect.Type, key string) (string, bool) {
	type node struct {
		typ  reflect.Type
		path string
	}
	visited := map[reflect.Type]bool{typ: true}
	queue := []node{{typ: typ}}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for i := 0; i < cur.typ.NumField(); i++ {
			f := cur.typ.Field(i)
			if f.PkgPath != "" && !f.Anonymous { // 未导出且非匿名，解析器不枚举
				continue
			}
			loadName, tagged, skip := tomlLoadName(f)
			if skip {
				continue
			}
			ft := f.Type
			if ft.Name() == "" && ft.Kind() == reflect.Pointer {
				ft = ft.Elem() // 匿名指针嵌入：解析器同样解引用后展平
			}
			if !tagged && f.Anonymous && ft.Kind() == reflect.Struct {
				if visited[ft] {
					continue
				}
				visited[ft] = true
				queue = append(queue, node{typ: ft, path: joinFieldPath(cur.path, ft.Name())})
				continue
			}
			if strings.EqualFold(loadName, key) {
				return joinFieldPath(cur.path, loadName), true
			}
		}
	}
	return "", false
}

// tomlLoadName 字段的 toml 承接名与跳过标志（解析器同款）：tag 名优先且算
// 显式命名，`toml:"-"` 整字段跳过，无 tag 用字段名。
func tomlLoadName(f reflect.StructField) (name string, tagged, skip bool) {
	if tag, ok := f.Tag.Lookup("toml"); ok {
		cut, _, _ := strings.Cut(tag, ",")
		if cut == "-" {
			return "", false, true
		}
		if cut != "" {
			return cut, true, false
		}
	}
	return f.Name, false, false
}

// joinFieldPath 嵌入展平后的字段路径（前缀为空即顶层字段）。
func joinFieldPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

// declaredModuleConfig 返回模块登记的配置结构体类型；未登记返回 nil。
func declaredModuleConfig(name string) reflect.Type {
	return snapshotMap(registeredConfigs.Load())[name]
}

// Module 读取模块当前生效配置里声明结构体解码出的值（Current().Modules[name].Config，
// 由加载链在解析时填入）。段缺席、未声明结构体或类型不符返回零值与 false：
// 未配置不是错误，模块自备缺省。
func Module[T any](name string) (T, bool) {
	var zero T
	v, ok := Current().Modules[name].Config.(T)
	if !ok {
		return zero, false
	}
	return v, true
}

// snapshotMap 解引用原子指针发布的 map 快照；nil 指针视作空表（索引 nil
// map 合法、range 空转），登记表写侧复制、读侧取值、段名核对三处共用。
func snapshotMap[K comparable, V any](m *map[K]V) map[K]V {
	if m == nil {
		return nil
	}
	return *m
}

// unknownModules 返回配置里无对应模块的 [modules.<name>] 段名（字母序）。
// 合法段名 = 装配清单名集合 ∪ 已登记配置结构体的模块名。无装配清单（nil）
// 且无结构体登记时无判定面，返回 nil（不核对）；空清单（登记了非 nil 空集）
// 是显式「无模块」，照常核对——所有段名都无对应模块。
func unknownModules(cfg *ProjectConfig) []string {
	names := registeredModules.Load()
	declared := registeredConfigs.Load()
	if names == nil && len(snapshotMap(declared)) == 0 {
		return nil
	}

	var unknown []string
	for name := range cfg.Modules {
		_, inNames := snapshotMap(names)[name]
		_, inDeclared := snapshotMap(declared)[name]
		if inNames || inDeclared {
			continue
		}
		unknown = append(unknown, name)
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

// undeclaredModuleConfigWarnings 登记了配置结构体却不在装配清单里的模块名
// （拼错或模块未安装）：该结构体永远不会被装配、其段也无人读取——与段名无
// 对应模块同一性质，点名告警。只在有装配清单（名集合非 nil）时核对：没有
// 清单就没有判定面。返回告警供调用方输出；无此类名返回 nil。
func undeclaredModuleConfigWarnings() []Warning {
	names := registeredModules.Load()
	if names == nil {
		return nil
	}
	manifest := *names

	var orphans []string
	for name := range snapshotMap(registeredConfigs.Load()) {
		if _, ok := manifest[name]; !ok {
			orphans = append(orphans, name)
		}
	}
	if len(orphans) == 0 {
		return nil
	}
	sort.Strings(orphans)
	return []Warning{{Message: "module config struct registered for a module outside the manifest (misspelled or module not installed)", Keys: orphans}}
}

// decodeModuleConfigs 把登记了配置结构体的模块段解码进 ModuleConfig.Config：
// 对配置里存在段的已登记模块，取合并展开后树的 [modules.<name>] 子树副本
// （浅拷贝上剔除平台级键——db_connect、redis_connect 由 ModuleConfig 显式
// 字段承接，留着会被模块结构体当成未声明键），编码回文本后解码到
// reflect.New(typ)。
// 子树不是 map 视作空段（零值结构体）。解码失败即报错并点名模块段：类型不符
// 是配置错误，不让模块带着半套零值起步；报错行号相对本段编码文本，不是原
// 文件。未消费的键只告警不报错，加 modules.<name>. 前缀返回，由调用方并入
// 未识别键告警——哪些键进了模块结构体以本次段级解码为准（整树解码看不到
// 模块结构体的字段），调用方据此跳过整树里同一模块段的键。未登记结构体的
// 模块不在此处理（段内键走 collectModuleExtras 的 Extras）。返回键字母序。
func decodeModuleConfigs(tree map[string]interface{}, cfg *ProjectConfig) ([]string, error) {
	declared := snapshotMap(registeredConfigs.Load())
	if len(declared) == 0 {
		return nil, nil
	}
	mods, _ := tree["modules"].(map[string]interface{})

	// 按名排序遍历：多段同时解码失败时报错指向固定，不随 map 迭代序漂移
	names := make([]string, 0, len(declared))
	for name := range declared {
		names = append(names, name)
	}
	sort.Strings(names)

	var unknown []string
	for _, name := range names {
		if _, present := cfg.Modules[name]; !present {
			continue // 段缺席：未配置不是错误，模块自备缺省，Config 留 nil
		}
		// 浅拷贝副本上剔除平台级键：不改原树（调用方后续仍在用），嵌套表
		// 只读不写、共享引用无妨
		sub, _ := mods[name].(map[string]interface{})
		section := make(map[string]interface{}, len(sub))
		for k, v := range sub {
			if !isPlatformModuleKey(k) {
				section[k] = v
			}
		}
		var buf bytes.Buffer
		if err := toml.NewEncoder(&buf).Encode(section); err != nil {
			return nil, xerror.Wrapf(err, "[modules.%s] 编码模块段失败", name)
		}
		v := reflect.New(declared[name])
		md, err := toml.Decode(buf.String(), v.Interface())
		if err != nil {
			return nil, xerror.Wrapf(err, "[modules.%s] 解析到模块声明的配置结构失败（行号相对本段）", name)
		}
		for _, key := range md.Undecoded() {
			unknown = append(unknown, append(toml.Key{"modules", name}, key...).String())
		}

		mc := cfg.Modules[name]
		mc.Config = v.Elem().Interface()
		cfg.Modules[name] = mc
	}
	sort.Strings(unknown)
	return unknown, nil
}

// isPlatformModuleKey 键是否为 ModuleConfig 显式承接的平台级键（键集见
// platformModuleKeys）：这些键由 ModuleConfig 的显式字段消费，段级解码取
// 子树副本前剔除，否则会被模块结构体当成未声明键点名告警。键按原样精确
// 比对（TOML 键大小写敏感），与整树解码的字段 tag 承接同口径。
func isPlatformModuleKey(key string) bool {
	for _, pk := range platformModuleKeys {
		if key == pk.Key {
			return true
		}
	}
	return false
}
