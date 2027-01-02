package config

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConfigReloadEnvChangeWarns 热重载边界（守护测试：
// TestConfigReloadEnvChangeWarns——docs/configuration.md「热重载边界」节
// 锚对拍）：不可热生效段（构造期定型）变更必须可检出——app.env 翻转
// 会让 Env().IsProd() 实时变而 gin mode 已定型（同进程半新半旧）。
func TestConfigReloadEnvChangeWarns(t *testing.T) {
	old := &ProjectConfig{}
	cur := &ProjectConfig{}
	cur.App.Env = "prod"

	changed := DiffUnhotReloadable(old, cur)
	require.Contains(t, changed, "app.env", "app.env 变更须可检出（需重启）")

	// 端口/隔离/会话键空间/引擎段各检一例
	cur = &ProjectConfig{}
	cur.Server.User.Addr = "0.0.0.0:9000"
	assert.Contains(t, DiffUnhotReloadable(old, cur), "server.user.addr")
	cur = &ProjectConfig{}
	cur.Server.OpenAPI.Isolation = "path"
	assert.Contains(t, DiffUnhotReloadable(old, cur), "server.openapi.isolation")
	cur = &ProjectConfig{}
	cur.Server.Admin.Session.DB = 12
	assert.Contains(t, DiffUnhotReloadable(old, cur), "server.admin.session.db")
	cur = &ProjectConfig{}
	cur.Producer.Engine = "kafka"
	assert.Contains(t, DiffUnhotReloadable(old, cur), "producer.engine")

	// access 令牌时长启动期定形：变更须可检出（需重启）
	cur = &ProjectConfig{}
	cur.App.AccessTokenTTL = 900
	assert.Contains(t, DiffUnhotReloadable(old, cur), "app.access_token_ttl")
}

// TestConfigReloadHotFieldsNoWarn 可热段（每请求读的件）变更不误报：
// 限流开关、幂等开关、CORS。日志级别**不在此列**——logger 构造期把级别
// 烤进 handler（重载无人重建），热改不生效须告警（构造期定型口径）。
func TestConfigReloadHotFieldsNoWarn(t *testing.T) {
	old := &ProjectConfig{}
	cur := &ProjectConfig{}
	cur.Server.User.RateLimit.Enabled = nilPtrBool(false)
	cur.Server.OpenAPI.Idempotency.Enabled = true
	cur.Server.User.CORS.Origins = []string{"https://a.com"}

	assert.Empty(t, DiffUnhotReloadable(old, cur), "可热段变更不应告警需重启")

	// 日志级别变更：正确告警（构造期烤死——排障盲区防护）
	cur = &ProjectConfig{}
	cur.App.Log.Level = "debug"
	assert.Contains(t, DiffUnhotReloadable(old, cur), "app.log",
		"日志级别构造期定型，热改须告警需重启")
}

// nilPtrBool 造 *bool（零值 false 的指针形态）。
func nilPtrBool(v bool) *bool { return &v }

// TestDiffUnhotReloadable_LogShipChange ship 段随 app.log 整段不可热：整段
// DeepEqual 比较，三级子段（ship 开关等）改动同样被拒——logger 直写件构造期
// 定型，重载无人重建，须告警需重启。
func TestDiffUnhotReloadable_LogShipChange(t *testing.T) {
	old := &ProjectConfig{}

	cur := *old
	cur.App.Log.Ship.Enabled = true
	assert.Contains(t, DiffUnhotReloadable(old, &cur), "app.log",
		"ship 变更随 app.log 整段可检出（需重启）")
}

// TestConfigReloadModuleSectionChangeRejected 模块私有配置段整段不可热：
// Extras 变更与声明结构体值变更（模块按构造期快照消费，重载无人重建）
// 都须可检出；两份配置 Modules 均为 nil 时不应误报。
func TestConfigReloadModuleSectionChangeRejected(t *testing.T) {
	old := &ProjectConfig{}

	cur := &ProjectConfig{}
	cur.Modules = map[string]ModuleConfig{"fake": {Extras: map[string]interface{}{"strict": true}}}
	assert.Contains(t, DiffUnhotReloadable(old, cur), "modules",
		"模块段 Extras 变更须可检出（需重启）")

	cur = &ProjectConfig{}
	cur.Modules = map[string]ModuleConfig{"fake": {Config: fakeModuleConfig{Name: "x"}}}
	assert.Contains(t, DiffUnhotReloadable(old, cur), "modules",
		"模块声明结构体值变更须可检出（需重启）")

	cur = &ProjectConfig{}
	assert.NotContains(t, DiffUnhotReloadable(old, cur), "modules",
		"Modules 均为 nil 不应误报")
}

// TestHotReloadBoundaryCoversAllSections 结构对拍（Review Focus #3 的
// 承诺落地）：ProjectConfig 展开到段级（app.log、server.user.cache、…），
// 每段必须出现在不可热清单或可热清单——新配置段漏登记即红（曾经只靠
// 编译期字段引用防改名，新段可静默漏出清单）。
func TestHotReloadBoundaryCoversAllSections(t *testing.T) {
	// 可热段（每请求读当前配置的件消费；覆盖规则=清单任一路径以该段为
	// 前缀或等于该段）
	hot := []string{
		"server.max_body_bytes",  // 每请求读当前配置
		"server.resource",        // 静态资源 host/path 运行期读（上传 URL/静态服务）
		"app.name",               // 展示名运行期读
		"server.user.rate_limit", // enabled 每请求读（限额挂载期读已入 unhot）
		"server.admin.rate_limit",
		"server.openapi.idempotency", // enabled 每请求读（window 挂载期读已入 unhot）
	}
	coveredBy := func(section string) bool {
		for _, f := range unhotReloadable {
			if f.path == section || strings.HasPrefix(f.path, section+".") {
				return true
			}
		}
		for _, h := range hot {
			if h == section || strings.HasPrefix(h, section+".") {
				return true
			}
		}
		return false
	}

	var missing []string
	ct := reflect.TypeOf(ProjectConfig{})
	for i := 0; i < ct.NumField(); i++ {
		top := ct.Field(i)
		sub := top.Type
		if sub.Kind() != reflect.Struct {
			// 非 struct 顶层字段（如 Modules map）无二级段可展开，整段
			// 按段名直接对拍两表
			if path := tomlName(top); !coveredBy(path) {
				missing = append(missing, path)
			}
			continue
		}
		for j := 0; j < sub.NumField(); j++ {
			path := tomlName(top) + "." + tomlName(sub.Field(j))
			if !coveredBy(path) {
				missing = append(missing, path)
			}
		}
	}
	require.Empty(t, missing, "配置段漏出热重载边界两表（新段须登记 hot/unhot 之一）：%v", missing)
}

// tomlName 字段配置路径段：有 toml tag 用 tag（权威）；无 tag（ProjectConfig
// 顶层段）用小写名。
func tomlName(f reflect.StructField) string {
	if tag := f.Tag.Get("toml"); tag != "" {
		return tag
	}
	return strings.ToLower(f.Name)
}

func TestHTTPCacheSectionsNotHotReloadable(t *testing.T) {
	old := &ProjectConfig{}

	cur := &ProjectConfig{}
	cur.Server.User.Cache.Enabled = true
	assert.Contains(t, DiffUnhotReloadable(old, cur), "server.user.cache")

	cur = &ProjectConfig{}
	cur.Server.Admin.Cache.Rules = []HTTPCacheRule{{Path: "/admin/account/users"}}
	assert.Contains(t, DiffUnhotReloadable(old, cur), "server.admin.cache")

	cur = &ProjectConfig{}
	cur.Server.OpenAPI.Cache.DefaultTTL = 60
	assert.Contains(t, DiffUnhotReloadable(old, cur), "server.openapi.cache")
}

// TestDiffUnhotReloadableDetectsEncryptionKey 凭证加密密钥改后需重启（密钥在
// 启动期注入 secrets，重载不重新注入）：两份配置只有 App.EncryptionKey 不同时，
// 变更须可检出。
func TestDiffUnhotReloadableDetectsEncryptionKey(t *testing.T) {
	old := &ProjectConfig{}
	cur := &ProjectConfig{}
	cur.App.EncryptionKey = "new-key"

	changed := DiffUnhotReloadable(old, cur)

	assert.Contains(t, changed, "app.encryption_key")
}

// TestConfigReloadPollIntervalChangeRejected 远程配置轮询间隔改后需重启（轮询器
// 启动期读）：nil → 显式 0（关闭）、显式值 30 → 60 均须可检出；指针不同但指向
// 值相同（两次 Load 的常态）不误报——比较的是指向值而非指针身份。
func TestConfigReloadPollIntervalChangeRejected(t *testing.T) {
	old := &ProjectConfig{}

	zero := 0
	cur := &ProjectConfig{}
	cur.App.ConfigPollInterval = &zero
	assert.Contains(t, DiffUnhotReloadable(old, cur), "app.config_poll_interval",
		"nil → 显式 0（关闭）须可检出（需重启）")

	thirty := 30
	cur = &ProjectConfig{}
	cur.App.ConfigPollInterval = &thirty
	assert.Contains(t, DiffUnhotReloadable(old, cur), "app.config_poll_interval")

	sixty := 60
	prev := &ProjectConfig{}
	prev.App.ConfigPollInterval = &thirty
	cur = &ProjectConfig{}
	cur.App.ConfigPollInterval = &sixty
	assert.Contains(t, DiffUnhotReloadable(prev, cur), "app.config_poll_interval",
		"显式值 30 → 60 须可检出（需重启）")

	// 同值不同指针不误报：两份配置各自造 *int——共享同一指针会让「实现
	// 改坏成指针身份比较」的缺陷也全绿（假钉），独立变量才钉得住指向值比较
	sameVal := 60
	same := &ProjectConfig{}
	same.App.ConfigPollInterval = &sameVal
	assert.NotContains(t, DiffUnhotReloadable(cur, same), "app.config_poll_interval",
		"指向值相同（指针必不同）不应误报需重启")
}
