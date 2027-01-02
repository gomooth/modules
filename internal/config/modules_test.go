package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 假模块配置结构体：仅登记/读取助手用例使用，不进任何模块装配清单。
type fakeModuleConfig struct {
	Name   string `toml:"name"`
	Strict *bool  `toml:"strict"`
}

type fakeWithDBConnect struct {
	DBConnect string `toml:"db_connect"`
}

type fakeWithRedisConnect struct {
	RedisConnect string `toml:"redis_connect"`
}

type fakeOtherConfig struct{ X int } // 同名异类型重登记用

type fakeEmbeddedDB struct {
	DBConnect string `toml:"db_connect"`
}

type fakeViaEmbed struct {
	fakeEmbeddedDB
}

type fakeUntaggedDB struct {
	DB_Connect string // 无 tag：解析器按字段名大小写不敏感兜底匹配
}

// fakeRichConfig 嵌套表与表数组承接：段级解码须覆盖 TOML 的全部表形态。
type fakeRichConfig struct {
	Name   string `toml:"name"`
	Strict *bool  `toml:"strict"`
	Nested struct {
		B int `toml:"b"`
	} `toml:"nested"`
	Items []struct {
		K string `toml:"k"`
	} `toml:"items"`
}

// fakeVarsConfig 变量引用承接：模块段的值同样经变量展开后才解码。
type fakeVarsConfig struct {
	APIKey string `toml:"api_key"`
	Opt    string `toml:"opt"`
	Req    string // 必选变量用例的落点字段
}

// resetModuleRegistries 复位本文件用例动过的两张包级登记表，保证同进程
// 重复执行（-count=2）不串台。
func resetModuleRegistries(t *testing.T) {
	t.Cleanup(func() {
		registeredConfigs.Store(nil)
		registeredModules.Store(nil)
	})
}

// TestRegisterModuleConfigRecordsType 登记后按模块名取回结构体类型；
// 未登记的名返回 nil。
func TestRegisterModuleConfigRecordsType(t *testing.T) {
	resetModuleRegistries(t)

	RegisterModuleConfig[fakeModuleConfig]("fake")
	assert.Equal(t, reflect.TypeOf(fakeModuleConfig{}), declaredModuleConfig("fake"))
	assert.Nil(t, declaredModuleConfig("ghost"), "未登记名应返回 nil")
}

// TestRegisterModuleConfigIdempotent 同类型重登记幂等不 panic、类型不变；
// 读 goroutine 运行期间既经历同型重登记（短路不换表）、也经历异名登记
// （copy-on-write 真实换表），任何时刻读快照都不应读到 nil 或异型条目。
func TestRegisterModuleConfigIdempotent(t *testing.T) {
	resetModuleRegistries(t)

	RegisterModuleConfig[fakeModuleConfig]("fake")
	first := declaredModuleConfig("fake")
	require.NotNil(t, first)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			typ := declaredModuleConfig("fake")
			if !assert.NotNil(t, typ, "并发读不应读到 nil 快照") {
				return
			}
			if !assert.True(t, typ == first, "并发读不应读到异型条目") {
				return
			}
		}
	}()

	assert.NotPanics(t, func() { RegisterModuleConfig[fakeModuleConfig]("fake") })
	RegisterModuleConfig[fakeOtherConfig]("more") // 异名登记触发真实换表
	close(stop)
	wg.Wait()

	assert.True(t, declaredModuleConfig("fake") == first, "换表后原有条目类型不变")
	assert.Equal(t, reflect.TypeOf(fakeOtherConfig{}), declaredModuleConfig("more"), "换表后新条目在表")
}

// TestRegisterModuleConfigPanics 登记期编程错误即炸（启动期暴露），不等到
// 配置解析：空名、非 struct、声明平台级键 db_connect、同名异类型重登记。
func TestRegisterModuleConfigPanics(t *testing.T) {
	resetModuleRegistries(t)

	assert.Panics(t, func() { RegisterModuleConfig[fakeModuleConfig]("") }, "空模块名应 panic")
	assert.Panics(t, func() { RegisterModuleConfig[int]("fake") }, "配置类型非 struct 应 panic")
	assert.Panics(t, func() { RegisterModuleConfig[fakeWithDBConnect]("fake") }, "声明 db_connect 应 panic")

	assert.NotPanics(t, func() { RegisterModuleConfig[fakeModuleConfig]("fake") })
	assert.Panics(t, func() { RegisterModuleConfig[fakeOtherConfig]("fake") }, "同名异类型重登记应 panic")
}

// TestRegisterModuleConfigRejectsRedisConnect 平台级键不止 db_connect 一个：
// redis_connect 同在拒绝之列，登记期即炸且文案点名键名。
func TestRegisterModuleConfigRejectsRedisConnect(t *testing.T) {
	resetModuleRegistries(t)

	var panicVal any
	func() {
		defer func() { panicVal = recover() }()
		RegisterModuleConfig[fakeWithRedisConnect]("fake")
	}()
	require.NotNil(t, panicVal, "声明 redis_connect 应 panic")
	assert.Contains(t, fmt.Sprint(panicVal), "redis_connect", "panic 文案应点名键名")
}

// TestDecodeModuleConfigsStripsRedisConnect 平台级键 redis_connect 在段级解码
// 前剔除：由 ModuleConfig.RedisConnect 承接，不进模块结构体（不产生未声明键
// 告警）、不进 Extras。
func TestDecodeModuleConfigsStripsRedisConnect(t *testing.T) {
	resetModuleRegistries(t)
	RegisterModuleConfig[fakeModuleConfig]("fake")

	cfg, warnings, err := ParseConfig([]byte(`[modules.fake]
redis_connect = "x"
name = "n"
`))
	require.NoError(t, err)

	mc := cfg.Modules["fake"]
	assert.Equal(t, "x", mc.RedisConnect, "平台级键应由 ModuleConfig.RedisConnect 承接")
	got, ok := mc.Config.(fakeModuleConfig)
	require.True(t, ok, "Config 应为登记的结构体类型, got %T", mc.Config)
	assert.Equal(t, "n", got.Name)
	assert.Nil(t, mc.Extras, "声明了结构体的模块段不进 Extras")

	_, found := findWarning(warnings, "config contains unrecognized keys (ignored)")
	assert.False(t, found, "平台级键不应被模块结构体点名告警, got: %+v", warnings)
}

// TestRegisterModuleConfigRejectsEmbeddedDBConnect 平台级键经匿名嵌入间接
// 声明同样在登记期拒绝——字段枚举与解析器同宽度（嵌入展平），不留绕过缝。
func TestRegisterModuleConfigRejectsEmbeddedDBConnect(t *testing.T) {
	resetModuleRegistries(t)

	assert.Panics(t, func() { RegisterModuleConfig[fakeViaEmbed]("fake") }, "匿名嵌入间接声明 db_connect 应 panic")
}

// TestRegisterModuleConfigRejectsUntaggedDBConnect 无 tag 字段按字段名大小写
// 不敏感兜底口径承接 db_connect（解析器同款），同样在登记期拒绝。解析器
// 不做去下划线归一：无下划线的 DBConnect 字段承接不到该键，不在拒之列。
func TestRegisterModuleConfigRejectsUntaggedDBConnect(t *testing.T) {
	resetModuleRegistries(t)

	assert.Panics(t, func() { RegisterModuleConfig[fakeUntaggedDB]("fake") }, "无 tag 的 DB_Connect 字段应 panic")
}

// TestModuleReadsDeclaredConfig 读侧经 Current() 取当前配置中模块段声明的
// 结构体值：类型相符返回值与 true；段缺席、类型不符、段在但未解码出值
// （未声明结构体或配置未含该段）返回零值与 false。
func TestModuleReadsDeclaredConfig(t *testing.T) {
	resetModuleRegistries(t)

	Swap(&ProjectConfig{Modules: map[string]ModuleConfig{
		"fake": {Config: fakeModuleConfig{Name: "n"}},
		"mute": {}, // 段存在但 Config 为 nil
	}})
	t.Cleanup(func() { Swap(&ProjectConfig{}) })

	got, ok := Module[fakeModuleConfig]("fake")
	assert.True(t, ok)
	assert.Equal(t, fakeModuleConfig{Name: "n"}, got)

	ghost, ok := Module[fakeModuleConfig]("ghost")
	assert.False(t, ok, "段缺席应返回 false")
	assert.Equal(t, fakeModuleConfig{}, ghost)

	mismatch, ok := Module[fakeOtherConfig]("fake")
	assert.False(t, ok, "类型不符应返回 false")
	assert.Equal(t, fakeOtherConfig{}, mismatch)

	empty, ok := Module[fakeModuleConfig]("mute")
	assert.False(t, ok, "段在但 Config 为 nil 应返回 false")
	assert.Equal(t, fakeModuleConfig{}, empty)
}

// TestRegisterModuleConfigCountsAsRegisteredName 登记即登记名：只出现在
// RegisterModuleConfig 里的段名也在段名核对的合法值域内，不点名告警。
func TestRegisterModuleConfigCountsAsRegisteredName(t *testing.T) {
	resetModuleRegistries(t)

	RegisterModuleNames([]string{"audit"})
	RegisterModuleConfig[fakeModuleConfig]("fake")

	_, warnings, err := ParseConfig([]byte("[modules.fake]\ndb_connect = \"p\"\n"))
	require.NoError(t, err)
	_, found := findWarning(warnings, "[modules.<name>] sections match no registered module (misspelled or module not installed)")
	assert.False(t, found, "已登记结构体的段名不应告警, got: %+v", warnings)
}

// TestParseConfigEmptyManifestWarnsAllSections 空清单（登记了非 nil 空集）
// 是显式「无模块」：没有豁免面，所有 [modules.*] 段名都无对应模块，逐一点名。
func TestParseConfigEmptyManifestWarnsAllSections(t *testing.T) {
	resetModuleRegistries(t)

	RegisterModuleNames([]string{})

	_, warnings, err := ParseConfig([]byte("[modules.ghost]\n"))
	require.NoError(t, err)
	w, ok := findWarning(warnings, "[modules.<name>] sections match no registered module (misspelled or module not installed)")
	require.True(t, ok, "空清单下段名应告警, got: %+v", warnings)
	assert.Equal(t, []string{"ghost"}, w.Keys)
}

// TestParseConfigStructOnlyRegistrationChecksSections 只登记配置结构体、没有
// 装配清单：登记即登记名，段名核对仍有判定面——陌生段照常点名。
func TestParseConfigStructOnlyRegistrationChecksSections(t *testing.T) {
	resetModuleRegistries(t)

	RegisterModuleConfig[fakeModuleConfig]("fake")

	_, warnings, err := ParseConfig([]byte("[modules.rbcc]\nstrict = false\n"))
	require.NoError(t, err)
	w, ok := findWarning(warnings, "[modules.<name>] sections match no registered module (misspelled or module not installed)")
	require.True(t, ok, "仅结构体登记时陌生段名仍应告警, got: %+v", warnings)
	assert.Equal(t, []string{"rbcc"}, w.Keys)
}

// TestModuleConfigDeclaredDecodesNestedAndArrays 登记了结构体的模块段解码出
// 结构体值：嵌套表、表数组与指针字段都按 TOML 形态承接；平台级键 db_connect
// 由 ModuleConfig.DBConnect 承接、不进结构体；段内键不再进 Extras、不算未识别。
func TestModuleConfigDeclaredDecodesNestedAndArrays(t *testing.T) {
	resetModuleRegistries(t)
	RegisterModuleConfig[fakeRichConfig]("fake")

	cfg, warnings, err := ParseConfig([]byte(`[modules.fake]
db_connect = "platform"
name = "n"
strict = true
[modules.fake.nested]
b = 2
[[modules.fake.items]]
k = "a"
[[modules.fake.items]]
k = "b"
`))
	require.NoError(t, err)

	mc := cfg.Modules["fake"]
	assert.Equal(t, "platform", mc.DBConnect)
	got, ok := mc.Config.(fakeRichConfig)
	require.True(t, ok, "Config 应为登记的结构体类型, got %T", mc.Config)
	assert.Equal(t, "n", got.Name)
	require.NotNil(t, got.Strict)
	assert.True(t, *got.Strict)
	assert.Equal(t, 2, got.Nested.B)
	require.Len(t, got.Items, 2)
	assert.Equal(t, "b", got.Items[1].K)
	assert.Nil(t, mc.Extras, "声明了结构体的模块段不再收进 Extras")

	_, found := findWarning(warnings, "config contains unrecognized keys (ignored)")
	assert.False(t, found, "全部键被结构体消费，不应有未识别键告警, got: %+v", warnings)
}

// TestModuleConfigDeclaredUndeclaredKeyWarns 声明了结构体后段内多出的键不再
// 静默进 Extras：按模块级解码的未消费键点名告警——键名回溯 modules.<name>.
// 前缀，与整树解码的告警同一形态（未匹配的嵌套表连表头一起列出）。
func TestModuleConfigDeclaredUndeclaredKeyWarns(t *testing.T) {
	resetModuleRegistries(t)
	RegisterModuleConfig[fakeModuleConfig]("fake")

	cfg, warnings, err := ParseConfig([]byte(`[modules.fake]
strictt = true

[modules.fake.prmes]
admin = true
`))
	require.NoError(t, err)
	assert.Nil(t, cfg.Modules["fake"].Extras)

	w, ok := findWarning(warnings, "config contains unrecognized keys (ignored)")
	require.True(t, ok, "多出的键应产生未识别键告警, got: %+v", warnings)
	assert.Equal(t, []string{"modules.fake.prmes", "modules.fake.prmes.admin", "modules.fake.strictt"}, w.Keys)
}

// TestModuleConfigDeclaredTypeMismatchFails 段内键与结构体字段类型不符是配置
// 错误而非告警：加载报错并点名模块段，不让模块带着半套零值起步。
func TestModuleConfigDeclaredTypeMismatchFails(t *testing.T) {
	resetModuleRegistries(t)
	RegisterModuleConfig[fakeModuleConfig]("fake")

	_, _, err := ParseConfig([]byte(`[modules.fake]
strict = "yes"
`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "[modules.fake]")
}

// TestModuleConfigDeclaredVariableExpansion 模块段的变量引用同样在解码前展开
// （整树展开先于段级解码）：普通引用与缺省值照常生效；必选变量未设置时在
// 展开期即报错，错误点名变量。
func TestModuleConfigDeclaredVariableExpansion(t *testing.T) {
	resetModuleRegistries(t)
	RegisterModuleConfig[fakeVarsConfig]("fake")

	file := filepath.Join(t.TempDir(), "config.toml")
	opts := LoadOptions{
		Vars:          MapVars(map[string]string{"FAKE_KEY": "k1"}),
		DisableDotenv: true,
	}
	require.NoError(t, os.WriteFile(file, []byte(`[modules.fake]
api_key = "${FAKE_KEY}"
opt = "${FAKE_OPT:-}"
`), 0o600))

	loaded, err := Load([]string{file}, opts)
	require.NoError(t, err)
	mc := loaded.Config.Modules["fake"]
	got, ok := mc.Config.(fakeVarsConfig)
	require.True(t, ok, "Config 应为登记的结构体类型, got %T", mc.Config)
	assert.Equal(t, "k1", got.APIKey)
	assert.Equal(t, "", got.Opt)

	require.NoError(t, os.WriteFile(file, []byte(`[modules.fake]
api_key = "${FAKE_KEY}"
opt = "${FAKE_OPT:-}"
req = "${FAKE_REQ:?必填}"
`), 0o600))
	_, err = Load([]string{file}, opts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "FAKE_REQ")
	assert.Contains(t, err.Error(), "modules.fake.req")
}

// TestModuleConfigDeclaredOverlayMerged 段级解码取的是合并展开后的树：主文件
// 与环境覆盖层各写同一模块段的不同键，解码出的结构体是两边合并后的结果。
func TestModuleConfigDeclaredOverlayMerged(t *testing.T) {
	resetModuleRegistries(t)
	RegisterModuleConfig[fakeModuleConfig]("fake")

	dir := t.TempDir()
	main := filepath.Join(dir, "config.toml")
	require.NoError(t, os.WriteFile(main, []byte("[modules.fake]\nstrict = true\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.local.toml"), []byte("[modules.fake]\nname = \"ov\"\n"), 0o600))

	loaded, err := Load([]string{main}, LoadOptions{
		StartupEnv:    EnvResolution{Value: "local", Kind: EnvLocal, Source: "flag"},
		DisableDotenv: true,
	})
	require.NoError(t, err)
	mc := loaded.Config.Modules["fake"]
	got, ok := mc.Config.(fakeModuleConfig)
	require.True(t, ok, "Config 应为登记的结构体类型, got %T", mc.Config)
	require.NotNil(t, got.Strict)
	assert.True(t, *got.Strict)
	assert.Equal(t, "ov", got.Name)
}

// TestModuleConfigUndeclaredModuleKeepsExtras 未登记结构体的模块段行为不变：
// 段内键照旧收进 Extras、不告警——声明式解码只作用于登记了结构体的模块。
func TestModuleConfigUndeclaredModuleKeepsExtras(t *testing.T) {
	resetModuleRegistries(t)
	RegisterModuleNames([]string{"fake", "legacy"})
	RegisterModuleConfig[fakeModuleConfig]("fake")

	cfg, warnings, err := ParseConfig([]byte(`[modules.fake]
strict = true

[modules.legacy]
strict = true
max_cache_seconds = 300
`))
	require.NoError(t, err)

	fake := cfg.Modules["fake"]
	assert.Nil(t, fake.Extras, "声明了结构体的模块段不进 Extras")
	got, ok := fake.Config.(fakeModuleConfig)
	require.True(t, ok, "Config 应为登记的结构体类型, got %T", fake.Config)
	require.NotNil(t, got.Strict)
	assert.True(t, *got.Strict)

	legacy := cfg.Modules["legacy"]
	assert.Nil(t, legacy.Config, "未登记结构体的模块段 Config 为 nil")
	assert.Equal(t, map[string]interface{}{"strict": true, "max_cache_seconds": int64(300)}, legacy.Extras)

	_, found := findWarning(warnings, "config contains unrecognized keys (ignored)")
	assert.False(t, found, "未声明键各归其位，不应有未识别键告警, got: %+v", warnings)
}

// TestModuleConfigDeclaredOutsideManifestWarns 登记了结构体却不在装配清单里的
// 模块名（拼错或模块未安装）：结构体永远不会被装配、其段无人读取——点名告警。
// 无装配清单（nil）时不核对；名集合里有它则不告警。
func TestModuleConfigDeclaredOutsideManifestWarns(t *testing.T) {
	resetModuleRegistries(t)
	RegisterModuleConfig[fakeModuleConfig]("fake")
	const message = "module config struct registered for a module outside the manifest (misspelled or module not installed)"

	RegisterModuleNames([]string{"audit"})
	_, warnings, err := ParseConfig([]byte("[modules.audit]\n"))
	require.NoError(t, err)
	w, ok := findWarning(warnings, message)
	require.True(t, ok, "结构体登记的模块名不在清单应告警, got: %+v", warnings)
	assert.Equal(t, []string{"fake"}, w.Keys)

	RegisterModuleNames([]string{"audit", "fake"})
	_, warnings, err = ParseConfig([]byte("[modules.audit]\n"))
	require.NoError(t, err)
	_, ok = findWarning(warnings, message)
	assert.False(t, ok, "清单内的模块名不应告警, got: %+v", warnings)

	registeredModules.Store(nil)
	_, warnings, err = ParseConfig([]byte("[modules.audit]\n"))
	require.NoError(t, err)
	_, ok = findWarning(warnings, message)
	assert.False(t, ok, "无装配清单时不核对, got: %+v", warnings)
}
