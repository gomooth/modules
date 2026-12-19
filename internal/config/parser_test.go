package config

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidate_DuplicateConnectName(t *testing.T) {
	cfg := &ProjectConfig{}
	cfg.Data.Persistent.Enabled = true
	cfg.Data.Persistent.Connects = []dBConnectConfig{
		{Name: "platform", Driver: "sqlite", Dsn: "a.db"},
		{Name: "platform", Driver: "sqlite", Dsn: "b.db"},
	}

	_, err := cfg.validate()
	if err == nil {
		t.Fatal("expected error for duplicate connect name, got nil")
	}
	if !strings.Contains(err.Error(), "duplicated") {
		t.Fatalf("error should mention duplicated, got: %v", err)
	}
}

func TestValidate_EmptyConnectName(t *testing.T) {
	cfg := &ProjectConfig{}
	cfg.Data.Persistent.Enabled = true
	cfg.Data.Persistent.Connects = []dBConnectConfig{
		{Name: "", Driver: "sqlite", Dsn: "a.db"},
	}

	_, err := cfg.validate()
	if err == nil {
		t.Fatal("expected error for empty connect name, got nil")
	}
	if !strings.Contains(err.Error(), "empty") {
		t.Fatalf("error should mention empty, got: %v", err)
	}
}

func TestValidate_UniqueConnectNames(t *testing.T) {
	cfg := &ProjectConfig{}
	cfg.Data.Persistent.Enabled = true
	cfg.Data.Persistent.Connects = []dBConnectConfig{
		{Name: "platform", Driver: "sqlite", Dsn: "a.db"},
		{Name: "analytics", Driver: "mysql", Dsn: "root@tcp(127.0.0.1)/analytics"},
	}

	if _, err := cfg.validate(); err != nil {
		t.Fatalf("expected nil for unique names, got: %v", err)
	}
}

func TestValidate_DisabledPersistentSkipsCheck(t *testing.T) {
	cfg := &ProjectConfig{}
	cfg.Data.Persistent.Enabled = false
	// 即使有重复名，disabled 时也不校验
	cfg.Data.Persistent.Connects = []dBConnectConfig{
		{Name: "platform", Driver: "sqlite", Dsn: "a.db"},
		{Name: "platform", Driver: "sqlite", Dsn: "b.db"},
	}

	if _, err := cfg.validate(); err != nil {
		t.Fatalf("expected nil when persistent disabled, got: %v", err)
	}
}

// TestValidate_IsolationIllegalValue 非法 isolation 取值必须报错——用例刻意
// 保持持久化禁用（零值）：钉死校验落位在「持久化未启用提前返回」守卫之前，
// 否则 storage 禁用态下非法值静默放行（校验落位陷阱）。
func TestValidate_IsolationIllegalValue(t *testing.T) {
	cfg := &ProjectConfig{} // Data.Persistent.Enabled 零值 = false
	cfg.Server.Admin.Isolation = "banana"

	_, err := cfg.validate()
	if err == nil {
		t.Fatal("非法 isolation 值应报错（即使持久化禁用）")
	}
	if !strings.Contains(err.Error(), "admin") || !strings.Contains(err.Error(), "isolation") {
		t.Fatalf("错误应点名端口与配置项, got: %v", err)
	}
}

// TestValidate_IsolationEmptyAllowed 空值（未配置）走端口缺省放行，不报错。
func TestValidate_IsolationEmptyAllowed(t *testing.T) {
	cfg := &ProjectConfig{}
	if _, err := cfg.validate(); err != nil {
		t.Fatalf("空 isolation 应放行（缺省模式）, got: %v", err)
	}
}

// TestServerIsolation 端口隔离访问器：缺省解析（admin/user=path、openapi=domain）、
// 显式覆盖、未登记端口 ok=false（新端口在 serverIsolation 登记表加一行即自动可用）。
func TestServerIsolation(t *testing.T) {
	cfg := &ProjectConfig{}
	cfg.Server.Admin.Isolation = "domain"

	cases := []struct {
		port, wantMode string
		wantOK         bool
	}{
		{"user", "path", true},
		{"admin", "domain", true},
		{"openapi", "domain", true},
		{"ftp", "", false},
	}
	for _, c := range cases {
		mode, ok := ServerIsolation(cfg, c.port)
		if ok != c.wantOK || mode != c.wantMode {
			t.Errorf("ServerIsolation(%q) = (%q, %v), want (%q, %v)", c.port, mode, ok, c.wantMode, c.wantOK)
		}
	}
}

// TestIsolationPorts 已登记端口清单（排序稳定，供 panic 文案动态生成）。
func TestIsolationPorts(t *testing.T) {
	ports := IsolationPorts()
	if len(ports) != 3 || ports[0] != "admin" || ports[1] != "openapi" || ports[2] != "user" {
		t.Errorf("IsolationPorts() = %v, want [admin openapi user]", ports)
	}
}

// TestValidateCoversAllRegisteredPorts 登记表全覆盖守护：临时向 serverIsolation
// 登记第四端口（getter 恒返非法值），validate 必须拒绝——否则新端口只登记
// map 不进校验循环，非法值静默放行（登记表单一权威的守护锚）。
func TestValidateCoversAllRegisteredPorts(t *testing.T) {
	serverIsolation["testport"] = portIsolationEntry{
		get:     func(c *ProjectConfig) string { return "banana" },
		defPath: true,
	}
	t.Cleanup(func() { delete(serverIsolation, "testport") })

	cfg := &ProjectConfig{}
	_, err := cfg.validate()
	if err == nil || !strings.Contains(err.Error(), "testport") {
		t.Fatalf("登记端口非法取值必须被 validate 拒绝并点名端口, got: %v", err)
	}
}

// TestModuleConfigExtras 模块私有配置通用载体（catch-all）：[modules.<name>]
// 段内未被显式字段（db_connect）消费的键收进 Extras——市场模块私有配置的
// 通用通道（模块侧自行断言解析、平台不感知键集）；显式字段不受影响。
func TestModuleConfigExtras(t *testing.T) {
	raw := `
[modules.rbac]
db_connect = "platform"
strict = true
max_cache_seconds = 300

[modules.account]
db_connect = "account-db"
`
	cfg, _, err := ParseConfig([]byte(raw))
	if err != nil {
		t.Fatalf("ParseConfig 解析失败: %v", err)
	}

	rbac, ok := cfg.Modules["rbac"]
	if !ok {
		t.Fatal("modules.rbac 段应存在")
	}
	if rbac.DBConnect != "platform" {
		t.Errorf("显式字段 db_connect 不应被 catch-all 吞掉: got %q", rbac.DBConnect)
	}
	if got, ok := rbac.Extras["strict"].(bool); !ok || !got {
		t.Errorf("Extras[\"strict\"] 应为 true: got %#v", rbac.Extras["strict"])
	}
	if got, ok := rbac.Extras["max_cache_seconds"].(int64); !ok || got != 300 {
		t.Errorf("Extras[\"max_cache_seconds\"] 应为 300: got %#v", rbac.Extras["max_cache_seconds"])
	}

	account, ok := cfg.Modules["account"]
	if !ok {
		t.Fatal("modules.account 段应存在")
	}
	if account.DBConnect != "account-db" {
		t.Errorf("account.db_connect = %q", account.DBConnect)
	}
	if _, exists := account.Extras["strict"]; exists {
		t.Error("account 段不应吸收其他段的键")
	}
}

// TestValidate_SessionMode 会话形态取值校验：非法值报错（点名配置项）、
// 合法两值与空（缺省 stateless）放行。
func TestValidate_SessionMode(t *testing.T) {
	cfg := &ProjectConfig{}
	cfg.App.SessionMode = "banana"
	_, err := cfg.validate()
	if err == nil {
		t.Fatal("非法 session_mode 应报错")
	}
	if !strings.Contains(err.Error(), "session_mode") {
		t.Fatalf("错误应点名配置项, got: %v", err)
	}

	for _, ok := range []string{"", "stateless", "stateful"} {
		c := &ProjectConfig{}
		c.App.SessionMode = ok
		if _, err := c.validate(); err != nil {
			t.Fatalf("合法取值 %q 应放行, got: %v", ok, err)
		}
	}
}

// TestParseLegacyRetiredKeysTolerated 存量配置兼容钉子：已退役键
// （redis 池参数 idle/active/wait/connect_timeout）在旧配置文件中存在时
// 解析不报错（未知键忽略并告警——移除字段不得使存量配置启动失败）。
func TestParseLegacyRetiredKeysTolerated(t *testing.T) {
	toml := `
[data.redis]
enabled = true
addr = "127.0.0.1:6379"
auth = ""
db = 0
idle = 100
active = 10
wait = true
connect_timeout = 3000
`
	cnf, _, err := ParseConfig([]byte(toml))
	if err != nil {
		t.Fatalf("存量配置带已退役键解析不应报错: %v", err)
	}
	if !cnf.Data.Redis.Enabled {
		t.Fatal("主键应照常解析生效")
	}
}

// TestValidate_DefaultSecretRejectedInProd 生产形态出厂默认 secret 拦截
// （fail-secure 防呆：默认值随 example 出厂公开，不换即可伪造 JWT）：显式
// prod 与未识别的取值（未配置、拼错——按生产形态处理）都拦，后者的报错
// 文案附带环境标识；显式的本地/测试环境不拦（开箱即用形态）。
func TestValidate_DefaultSecretRejectedInProd(t *testing.T) {
	validateWith := func(env string) error {
		cfg := &ProjectConfig{}
		cfg.App.Env = env
		cfg.App.Secret = DefaultExampleSecret
		_, err := cfg.validate()
		return err
	}

	// 显式 prod：报错，文案点名 secret
	for _, env := range []string{"prod", "production"} {
		err := validateWith(env)
		require.Error(t, err, "env=%q 生产环境携带出厂默认 secret 应报错, got: %v", env, err)
		assert.Contains(t, err.Error(), "secret", "env=%q 错误应指明 secret 项", env)
	}

	// 未识别的取值同属生产形态：报错，且文案点名环境标识（否则部署只看到
	// 「必须更换密钥」却不知缘由）
	for _, env := range []string{"", "dev", "staging"} {
		err := validateWith(env)
		require.Error(t, err, "env=%q 未识别取值按生产形态处理：携带出厂默认 secret 应报错并点名环境标识, got: %v", env, err)
		assert.Contains(t, err.Error(), "secret", "env=%q 错误应指明 secret 项", env)
		assert.Contains(t, err.Error(), "env", "env=%q 错误应指明环境标识", env)
	}

	// 显式的本地/测试环境：不拦（开箱即用）
	for _, env := range []string{"local", "localhost", "test", "qa"} {
		assert.NoError(t, validateWith(env), "env=%q 本地/测试环境默认 secret 不拦（开箱即用）", env)
	}
}

// TestValidate_UnrecognizedEnvWarns 环境标识未识别的取值（未配置、拼错）
// 校验时返回告警但不报错；合法取值不告警。
func TestValidate_UnrecognizedEnvWarns(t *testing.T) {
	for _, env := range []string{"", "dev", "staging"} {
		cfg := &ProjectConfig{}
		cfg.App.Env = env
		cfg.App.Secret = "not-empty"        // 免受空 secret 告警干扰（该告警另有专项用例）
		cfg.App.EncryptionKey = "not-empty" // 免受空 encryption_key 告警干扰
		warnings, err := cfg.validate()
		require.NoError(t, err, "env=%q 未识别取值只告警不报错", env)
		require.Len(t, warnings, 1, "env=%q 未识别取值应恰有一条告警, got: %+v", env, warnings)
		assert.Equal(t, fmt.Sprintf(`[app].env = %q is not a recognized value, treated as production (legal: prod, production, local, localhost, test, qa)`, env),
			warnings[0].Message, "env=%q 告警文案", env)
	}

	for _, env := range []string{"prod", "production", "local", "localhost", "test", "qa"} {
		cfg := &ProjectConfig{}
		cfg.App.Env = env
		cfg.App.Secret = "not-empty"        // 免受空 secret 告警干扰（该告警另有专项用例）
		cfg.App.EncryptionKey = "not-empty" // 免受空 encryption_key 告警干扰
		warnings, err := cfg.validate()
		require.NoError(t, err, "env=%q 合法取值不应报错", env)
		assert.Empty(t, warnings, "env=%q 合法取值不应告警, got: %+v", env, warnings)
	}
}

// TestValidate_DefaultSecretCaseInsensitiveProd prod 判定与 global/env.go
// 同源（大小写不敏感）：env="Prod" 绕过弱凭据闸是哑火路径。
func TestValidate_DefaultSecretCaseInsensitiveProd(t *testing.T) {
	cfg := &ProjectConfig{}
	cfg.App.Env = "Prod"
	cfg.App.Secret = DefaultExampleSecret

	if _, err := cfg.validate(); err == nil {
		t.Fatal("env=Prod（大小写变体）携带默认 secret 同样应被拦截")
	}
}

// TestParseConfigWarnsUnknownKeys 未识别键告警：结构体没有对应字段的键
// （拼错、已退役）解析时点名告警，不再静默忽略；模块私有段（modules.*）
// 走 Extras 通用通道，属合法未消费键，不告警。解析管线在变量展开后编码回
// 文本再解码：隐式中间表（写 [modules.rbac.a.b] 而不写 [modules.rbac.a]
// 表头）下的嵌套子树物化为表值、整棵随 Extras 可达，同样不告警。
func TestParseConfigWarnsUnknownKeys(t *testing.T) {
	raw := `[app]
id = "x"

[server.admin.rate_limt]
ip_per_minute = 1

[modules.audit]
db_connect = "platform"

[modules.rbac.perm]
admin = true

[modules.rbac.a.b]
x = 1
`
	cfg, warnings, err := ParseConfig([]byte(raw))
	require.NoError(t, err)
	w, ok := findWarning(warnings, "config contains unrecognized keys (ignored)")
	require.True(t, ok, "未识别键应产生告警, got: %+v", warnings)
	assert.Contains(t, w.Keys, "server.admin.rate_limt.ip_per_minute")
	assert.NotContains(t, w.Keys, "modules.rbac.perm", "段内直接写下的嵌套表随 Extras 表值可达，不告警")
	assert.NotContains(t, w.Keys, "modules.rbac.a.b.x", "隐式中间表下的嵌套子树整棵进 Extras，不告警")
	for _, key := range w.Keys {
		assert.NotContains(t, key, "audit", "模块私有键走既有通道，不告警")
	}

	// 隐式中间表下的子树经 Extras 通道对模块可达：rbac.Extras["a"] 为表值，
	// 其下 b.x 取得原值
	a, ok := cfg.Modules["rbac"].Extras["a"].(map[string]interface{})
	require.True(t, ok, `rbac.Extras["a"] 应为表值, got: %#v`, cfg.Modules["rbac"].Extras["a"])
	b, ok := a["b"].(map[string]interface{})
	require.True(t, ok, `Extras["a"]["b"] 应为表值, got: %#v`, a["b"])
	assert.Equal(t, int64(1), b["x"], "整棵子树应经 Extras 可达")
}

// TestParseConfigWarnsUnknownModuleSections 模块私有段段名无对应模块（拼错
// 或模块未安装）解析时点名告警：段内键进了 Extras 也无人读取，空表没有未
// 解码键，按解析后的段名集合核对；已登记的模块名不告警。
func TestParseConfigWarnsUnknownModuleSections(t *testing.T) {
	RegisterModuleNames([]string{"audit"})
	t.Cleanup(func() { registeredModules.Store(nil) })

	raw := `[modules.audit]
db_connect = "platform"

[modules.rbcc]
strict = false

[modules.ghost]
`
	_, warnings, err := ParseConfig([]byte(raw))
	require.NoError(t, err)
	w, ok := findWarning(warnings, "[modules.<name>] sections match no registered module (misspelled or module not installed)")
	require.True(t, ok, "段名无对应模块应产生告警, got: %+v", warnings)
	assert.Equal(t, []string{"ghost", "rbcc"}, w.Keys)
}

// TestParseConfigNoModuleNamesSkipsSectionCheck 未登记模块名（无装配清单）
// 时没有判定面，不核对段名、不告警。
func TestParseConfigNoModuleNamesSkipsSectionCheck(t *testing.T) {
	registeredModules.Store(nil)

	_, warnings, err := ParseConfig([]byte("[modules.rbcc]\nstrict = false\n"))
	require.NoError(t, err)
	_, found := findWarning(warnings, "[modules.<name>] sections match no registered module (misspelled or module not installed)")
	assert.False(t, found, "未登记模块名时不应告警, got: %+v", warnings)
}

// findWarning 按文案在告警列表里取告警（文案即告警的身份）。
func findWarning(warnings []Warning, message string) (Warning, bool) {
	for _, w := range warnings {
		if w.Message == message {
			return w, true
		}
	}
	return Warning{}, false
}

// TestParseConfigReturnsWarnings 解析把各类告警作为列表返回而不直接输出
// （输出时机归调用方——日志器就位之后）：未识别键在前，其后是校验期的环境
// 标识与链路采样率告警；校验报错时不返回告警（启动以报错为准）。
func TestParseConfigReturnsWarnings(t *testing.T) {
	raw := `[app]
id = "x"
env = "devn"

[app.trace]
enabled = true

[server.admin.rate_limt]
ip_per_minute = 1
`
	cfg, warnings, err := ParseConfig([]byte(raw))
	require.NoError(t, err)
	require.NotNil(t, cfg)
	messages := make([]string, 0, len(warnings))
	for _, w := range warnings {
		messages = append(messages, w.Message)
	}
	assert.Equal(t, []string{
		"config contains unrecognized keys (ignored)",
		`[app].env = "devn" is not a recognized value, treated as production (legal: prod, production, local, localhost, test, qa)`,
		"[app].secret 为空：JWT 无法签发，登录会失败——请设置 [app].secret 后重启",
		"[app].encryption_key 为空：凭证相关功能不可用——请设置 [app].encryption_key 后重启（留空 = 不启用）",
		"[app.trace] enabled but sample_ratio unset (0.0) — all spans dropped; set sample_ratio = 1.0 to sample all",
	}, messages)

	invalid := `[app]
env = "devn"
secret = "` + DefaultExampleSecret + `"
`
	cfg, warnings, err = ParseConfig([]byte(invalid))
	require.Error(t, err, "环境标识未识别按生产形态处理：出厂密钥应被拦截")
	assert.Nil(t, cfg)
	assert.Empty(t, warnings, "校验报错时不返回告警")
}

// TestLogWarnings 告警输出到默认日志器：带键的告警附 keys 属性，不带键的
// 只输出文案。
func TestLogWarnings(t *testing.T) {
	var buf bytes.Buffer
	saved := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(saved) })

	LogWarnings([]Warning{{Message: "with-keys", Keys: []string{"a.b", "c.d"}}, {Message: "no-keys"}})

	out := buf.String()
	assert.Contains(t, out, `msg=with-keys keys="[a.b c.d]"`)
	assert.Contains(t, out, "msg=no-keys")
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "msg=no-keys") {
			assert.NotContains(t, line, "keys=", "不带键的告警不应有 keys 属性")
		}
	}
}

// TestJobTimeoutParse [job].timeout 指针语义：未配置（nil）与显式 0（关闭）
// 及正整数秒必须可区分。
func TestJobTimeoutParse(t *testing.T) {
	cnf, _, err := ParseConfig([]byte(""))
	require.NoError(t, err)
	assert.Nil(t, cnf.Job.Timeout, "未配置 [job] 时应为 nil（取缺省，而非关闭）")

	cnf, _, err = ParseConfig([]byte("[job]\ntimeout = 0\n"))
	require.NoError(t, err)
	require.NotNil(t, cnf.Job.Timeout)
	assert.Equal(t, int64(0), *cnf.Job.Timeout)

	cnf, _, err = ParseConfig([]byte("[job]\ntimeout = 90\n"))
	require.NoError(t, err)
	require.NotNil(t, cnf.Job.Timeout)
	assert.Equal(t, int64(90), *cnf.Job.Timeout)
}

// TestValidateJobTimeoutMovedIntoNumeric [job].timeout 校验并入数值口径段后
// 文案不变：负数解析期报错，点名键、合法范围、0 的语义与缺省值。
func TestValidateJobTimeoutMovedIntoNumeric(t *testing.T) {
	_, _, err := ParseConfig([]byte("[job]\ntimeout = -1\n"))
	require.Error(t, err)
	assert.EqualError(t, err, fmt.Sprintf("[job].timeout 非法取值 -1（合法：>=0 的整数秒，0 = 关闭；缺省 %d）", int64(DefaultJobTimeout/time.Second)))
}

// TestValidateNumericRanges 数值口径校验：负数与越界取值解析期报错，文案点名
// 键、实际取值、合法范围与 0 的语义（此前除 [job].timeout 外一律静默放行，
// 靠消费点收敛或启动期才报）；0 一律放行——缺省型取缺省、合法零型取自身
// 语义。用例不带 [data.persistent].enabled：钉死数值校验落位在「持久化未
// 启用提前返回」守卫之前（校验落位陷阱，同 TestValidate_IsolationIllegalValue）；
// 连接数组的池参数是唯一例外，只在启用时校验（与连接名校验同门控）。
func TestValidateNumericRanges(t *testing.T) {
	// 用例统一带 [app].env = "local"，免出厂密钥拦截路径干扰
	const localApp = "[app]\nenv = \"local\"\n"
	parse := func(toml string) error {
		_, _, err := ParseConfig([]byte(toml))
		return err
	}

	type numericCase struct{ name, toml, want string }

	// 负数与越界用例：此前解析期不报错或静默收敛的键逐一钉死文案全文（含越界
	// 两端：机器 ID 上界加一、采样率负数）；[job].timeout 既有校验并入后文案不变
	negative := []numericCase{
		{"server.max_body_bytes", "[server]\nmax_body_bytes = -1\n",
			fmt.Sprintf("[server].max_body_bytes 非法取值 -1（合法：>=0 的整数；0 = 取缺省 %d）", DefaultMaxBodyBytes)},
		{"server.shutdown_timeout", "[server]\nshutdown_timeout = -1\n",
			fmt.Sprintf("[server].shutdown_timeout 非法取值 -1（合法：>=0 的整数秒；0 = 取缺省 %d）", DefaultShutdownTimeoutSeconds)},
		{"app.access_token_ttl", "access_token_ttl = -1\n",
			fmt.Sprintf("[app].access_token_ttl 非法取值 -1（合法：>=0 的整数秒；0 = 取缺省 %d）", DefaultAccessTokenTTLSeconds)},
		{"server.user.session.db", "[server.user.session]\ndb = -1\n",
			fmt.Sprintf("[server.user.session].db 非法取值 -1（合法：>=0 的整数；0 = 取缺省 %d）", DefaultUserSessionRedisDB)},
		{"server.user.cache.default_ttl", "[server.user.cache]\ndefault_ttl = -1\n",
			fmt.Sprintf("[server.user.cache].default_ttl 非法取值 -1（合法：>=0 的整数秒；0 = 取缺省 %d）", DefaultHTTPCacheTTLSeconds)},
		{"server.user.cache.db", "[server.user.cache]\ndb = -1\n",
			"[server.user.cache].db 非法取值 -1（合法：>=0 的整数；0 = Redis 缺省库）"},
		{"server.openapi.idempotency.window_seconds", "[server.openapi.idempotency]\nwindow_seconds = -1\n",
			fmt.Sprintf("[server.openapi.idempotency].window_seconds 非法取值 -1（合法：>=0 的整数秒；0 = 取缺省 %d）", DefaultIdempotencyWindowSeconds)},
		{"server.user.rate_limit.ip_per_minute", "[server.user.rate_limit]\nip_per_minute = -1\n",
			fmt.Sprintf("[server.user.rate_limit].ip_per_minute 非法取值 -1（合法：>=0 的整数；0 = 取缺省 %d）", DefaultLoginRateIPPerMinute)},
		{"data.cache.redis.db", "[data.cache.redis]\ndb = -1\n",
			"[data.cache.redis].db 非法取值 -1（合法：>=0 的整数；0 = Redis 缺省库）"},
		{"app.idgen_worker_id 负数", "idgen_worker_id = -1\n",
			fmt.Sprintf("[app].idgen_worker_id 非法取值 -1（合法：0-%d 的整数；0 = 单进程形态）", MaxIDGenWorkerID)},
		{"app.idgen_worker_id 越界", "idgen_worker_id = 2000\n",
			fmt.Sprintf("[app].idgen_worker_id 非法取值 2000（合法：0-%d 的整数；0 = 单进程形态）", MaxIDGenWorkerID)},
		{"app.idgen_worker_id 上界加一", "idgen_worker_id = 1024\n",
			fmt.Sprintf("[app].idgen_worker_id 非法取值 1024（合法：0-%d 的整数；0 = 单进程形态）", MaxIDGenWorkerID)},
		{"app.trace.sample_ratio 越界", "[app.trace]\nsample_ratio = 1.5\n",
			"[app.trace].sample_ratio 非法取值 1.5（合法：0-1；0 = 全丢弃）"},
		{"app.trace.sample_ratio 负数", "[app.trace]\nsample_ratio = -0.1\n",
			"[app.trace].sample_ratio 非法取值 -0.1（合法：0-1；0 = 全丢弃）"},
		{"app.trace.sample_ratio nan", "[app.trace]\nsample_ratio = nan\n",
			"[app.trace].sample_ratio 非法取值 NaN（合法：0-1；0 = 全丢弃）"},
		{"job.timeout", "[job]\ntimeout = -1\n",
			fmt.Sprintf("[job].timeout 非法取值 -1（合法：>=0 的整数秒，0 = 关闭；缺省 %d）", int64(DefaultJobTimeout/time.Second))},
		{"app.config_poll_interval", "config_poll_interval = -1\n",
			fmt.Sprintf("[app].config_poll_interval 非法取值 -1（合法：>=0 的整数秒；0 = 关闭；缺省 %d）", DefaultConfigPollIntervalSeconds)},

		// 同构段逐端口、同构键逐实例的其余清单键
		{"server.admin.rate_limit.ip_per_minute", "[server.admin.rate_limit]\nip_per_minute = -1\n",
			fmt.Sprintf("[server.admin.rate_limit].ip_per_minute 非法取值 -1（合法：>=0 的整数；0 = 取缺省 %d）", DefaultLoginRateIPPerMinute)},
		{"server.user.rate_limit.account_per_minute", "[server.user.rate_limit]\naccount_per_minute = -1\n",
			fmt.Sprintf("[server.user.rate_limit].account_per_minute 非法取值 -1（合法：>=0 的整数；0 = 取缺省 %d）", DefaultLoginRateAccountPerMinute)},
		{"server.admin.rate_limit.account_per_minute", "[server.admin.rate_limit]\naccount_per_minute = -1\n",
			fmt.Sprintf("[server.admin.rate_limit].account_per_minute 非法取值 -1（合法：>=0 的整数；0 = 取缺省 %d）", DefaultLoginRateAccountPerMinute)},
		{"server.admin.session.db", "[server.admin.session]\ndb = -1\n",
			fmt.Sprintf("[server.admin.session].db 非法取值 -1（合法：>=0 的整数；0 = 取缺省 %d）", DefaultAdminSessionRedisDB)},
		{"server.admin.cache.default_ttl", "[server.admin.cache]\ndefault_ttl = -1\n",
			fmt.Sprintf("[server.admin.cache].default_ttl 非法取值 -1（合法：>=0 的整数秒；0 = 取缺省 %d）", DefaultHTTPCacheTTLSeconds)},
		{"server.openapi.cache.default_ttl", "[server.openapi.cache]\ndefault_ttl = -1\n",
			fmt.Sprintf("[server.openapi.cache].default_ttl 非法取值 -1（合法：>=0 的整数秒；0 = 取缺省 %d）", DefaultHTTPCacheTTLSeconds)},
		{"server.admin.cache.db", "[server.admin.cache]\ndb = -1\n",
			"[server.admin.cache].db 非法取值 -1（合法：>=0 的整数；0 = Redis 缺省库）"},
		{"server.openapi.cache.db", "[server.openapi.cache]\ndb = -1\n",
			"[server.openapi.cache].db 非法取值 -1（合法：>=0 的整数；0 = Redis 缺省库）"},
		{"data.redis.db", "[data.redis]\ndb = -1\n",
			"[data.redis].db 非法取值 -1（合法：>=0 的整数；0 = Redis 缺省库）"},
		{"data.locker.redis.db", "[data.locker.redis]\ndb = -1\n",
			"[data.locker.redis].db 非法取值 -1（合法：>=0 的整数；0 = Redis 缺省库）"},
		{"consumer.redis.db", "[consumer.redis]\ndb = -1\n",
			"[consumer.redis].db 非法取值 -1（合法：>=0 的整数；0 = Redis 缺省库）"},
		{"producer.redis.db", "[producer.redis]\ndb = -1\n",
			"[producer.redis].db 非法取值 -1（合法：>=0 的整数；0 = Redis 缺省库）"},
	}
	for _, c := range negative {
		t.Run(c.name, func(t *testing.T) {
			err := parse(localApp + "\n" + c.toml)
			require.Error(t, err, "负数/越界取值应解析期报错")
			assert.EqualError(t, err, c.want)
		})
	}

	// 缓存规则级 ttl：文案按下标定位并带规则 path（三端口同款）
	for _, port := range []string{"user", "admin", "openapi"} {
		t.Run("server."+port+".cache.rules[0].ttl", func(t *testing.T) {
			err := parse(fmt.Sprintf("%s\n[[server.%s.cache.rules]]\npath = \"/user/account/users/:id\"\nttl = -1\n", localApp, port))
			require.Error(t, err, "规则 ttl 负数应解析期报错")
			assert.EqualError(t, err, fmt.Sprintf("[server.%s.cache.rules[0]].ttl 非法取值 -1（合法：>=0 的整数秒；0 = 取段级 default_ttl（缺省 %d））——规则 path \"/user/account/users/:id\"", port, DefaultHTTPCacheTTLSeconds))
		})
	}

	// 连接池三键：文案按连接名定位（数组元素没有稳定的配置键）；持久存储
	// 启用才校验——下一用例钉住门控
	connect := func(pool string) string {
		return localApp + "\n[data.persistent]\nenabled = true\n\n[[data.persistent.connects]]\nname = \"platform\"\ntype = \"sqlite\"\ndsn = \"platform.db\"\n" + pool
	}
	for _, c := range []numericCase{
		{"max_idle", "max_idle = -1\n", "[data.persistent.connects.platform].max_idle 非法取值 -1（合法：>=0 的整数；0 = 驱动缺省）"},
		{"max_open", "max_open = -1\n", "[data.persistent.connects.platform].max_open 非法取值 -1（合法：>=0 的整数；0 = 驱动缺省）"},
		{"max_life_time", "max_life_time = -1\n", "[data.persistent.connects.platform].max_life_time 非法取值 -1（合法：>=0 的整数秒；0 = 驱动缺省）"},
	} {
		t.Run("data.persistent.connects."+c.name, func(t *testing.T) {
			err := parse(connect(c.toml))
			require.Error(t, err)
			assert.EqualError(t, err, c.want)
		})
	}

	// 持久存储未启用：连接数组不校验（与连接名重复/为空同一门控）
	assert.NoError(t, parse(localApp+"\n[[data.persistent.connects]]\nname = \"platform\"\nmax_open = -1\n"),
		"持久存储未启用时连接数组校验跳过")

	// 放行：清单内全部键取 0、采样率上界 1.0、机器 ID 上界、定时任务超时 0（关闭）
	assert.NoError(t, parse(localApp+`
access_token_ttl = 0
idgen_worker_id = 0

[app.trace]
sample_ratio = 0.0

[server]
max_body_bytes = 0
shutdown_timeout = 0

[server.user.rate_limit]
ip_per_minute = 0
account_per_minute = 0

[server.admin.rate_limit]
ip_per_minute = 0
account_per_minute = 0

[server.user.session]
db = 0

[server.admin.session]
db = 0

[server.openapi.idempotency]
window_seconds = 0

[server.user.cache]
db = 0
default_ttl = 0
[[server.user.cache.rules]]
path = "/zero"
ttl = 0

[server.admin.cache]
db = 0
default_ttl = 0

[server.openapi.cache]
db = 0
default_ttl = 0

[data.persistent]
enabled = true
[[data.persistent.connects]]
name = "platform"
type = "sqlite"
dsn = "platform.db"
max_idle = 0
max_open = 0
max_life_time = 0

[data.redis]
db = 0

[data.cache.redis]
db = 0

[data.locker.redis]
db = 0

[consumer.redis]
db = 0

[producer.redis]
db = 0

[job]
timeout = 0
`), "清单内全部键取 0 应放行")

	assert.NoError(t, parse(localApp+"\n[app.trace]\nsample_ratio = 1.0\n"), "采样率上界 1.0 应放行")
	assert.NoError(t, parse(localApp+"idgen_worker_id = 1023\n"), "机器 ID 上界 1023 应放行")
	assert.NoError(t, parse(localApp+"\n[job]\ntimeout = 0\n"), "定时任务超时 0（关闭）应放行")
	assert.NoError(t, parse(localApp+"config_poll_interval = 0\n"), "轮询间隔 0（关闭）应放行")

	// 会话 DB 不设上界：库号上界随服务端 databases 配置，钉死会拦自定义部署
	for _, port := range []string{"user", "admin"} {
		for _, db := range []string{"15", "64"} {
			assert.NoError(t, parse(fmt.Sprintf("%s\n[server.%s.session]\ndb = %s\n", localApp, port, db)),
				"server.%s.session.db = %s 应放行（不设上界）", port, db)
		}
	}
}

func TestValidateHTTPCacheRules(t *testing.T) {
	cfgWithRule := func(port string, rule HTTPCacheRule) *ProjectConfig {
		cfg := &ProjectConfig{}
		switch port {
		case "user":
			cfg.Server.User.Cache.Rules = []HTTPCacheRule{rule}
		case "admin":
			cfg.Server.Admin.Cache.Rules = []HTTPCacheRule{rule}
		case "openapi":
			cfg.Server.OpenAPI.Cache.Rules = []HTTPCacheRule{rule}
		}
		return cfg
	}

	for _, port := range []string{"user", "admin", "openapi"} {
		_, err := cfgWithRule(port, HTTPCacheRule{Path: "/x/y/:id"}).validate()
		assert.NoError(t, err, "port=%s 合法受保护规则应通过", port)

		_, err = cfgWithRule(port, HTTPCacheRule{Path: ""}).validate()
		require.Error(t, err, "port=%s 空 path 应报错", port)
		assert.Contains(t, err.Error(), fmt.Sprintf("[server.%s].cache.rules[0].path", port))

		_, err = cfgWithRule(port, HTTPCacheRule{Path: "users"}).validate()
		require.Error(t, err, "port=%s 非 / 开头 path 应报错", port)
		assert.Contains(t, err.Error(), fmt.Sprintf("[server.%s].cache.rules[0].path", port))

		_, err = cfgWithRule(port, HTTPCacheRule{Path: "/x", Scope: "pubic"}).validate()
		require.Error(t, err, "port=%s 非法 scope 应报错", port)
		assert.Contains(t, err.Error(), fmt.Sprintf("[server.%s].cache.rules[0].scope", port))
		if port == "openapi" {
			// 开放面的提示不得把 public 列为合法——其下两行的分支会拒绝 public
			assert.Contains(t, err.Error(), "开放面不支持 public", "port=%s 非法 scope 的提示应说明开放面不支持 public", port)
			assert.NotContains(t, err.Error(), "public=公开路由", "port=%s 非法 scope 的提示不应把 public 列为合法取值", port)
		}
	}

	for _, port := range []string{"user", "admin"} {
		_, err := cfgWithRule(port, HTTPCacheRule{Path: "/x/y/:id", Scope: "public"}).validate()
		assert.NoError(t, err, "port=%s 合法公开规则应通过", port)
	}

	_, err := cfgWithRule("openapi", HTTPCacheRule{Path: "/x/y/:id", Scope: "public"}).validate()
	require.Error(t, err, "openapi 端口不支持 scope = public")
	assert.Contains(t, err.Error(), "[server.openapi].cache.rules[0].scope")

	falseVal := false
	_, err = cfgWithRule("user", HTTPCacheRule{Path: "/x", ByUser: &falseVal}).validate()
	assert.NoError(t, err, "user 端口允许 by_user = false")

	_, err = cfgWithRule("openapi", HTTPCacheRule{Path: "/x", ByUser: &falseVal}).validate()
	require.Error(t, err, "openapi 端口不支持 by_user = false")
	assert.Contains(t, err.Error(), "[server.openapi].cache.rules[0].by_user")
}

// TestValidateWarnsOnEmptySecret 空 secret 的早期暴露：[app].secret 为空时配置
// 照常通过校验（不报错——最小测试配置可以不带 secret，报错会波及大量用例），
// 但校验期返回告警，文案说明 JWT 无法签发、登录会失败；secret 非空时不告警。
func TestValidateWarnsOnEmptySecret(t *testing.T) {
	cfg := &ProjectConfig{} // App.Secret 零值 = 空
	warnings, err := cfg.validate()
	require.NoError(t, err, "空 secret 不应使校验失败")
	var found bool
	for _, w := range warnings {
		if strings.Contains(w.Message, "secret") &&
			strings.Contains(w.Message, "JWT") && strings.Contains(w.Message, "登录") {
			found = true
			assert.NotEmpty(t, w.Keys, "空 secret 告警应点名配置键")
		}
	}
	assert.True(t, found, "空 secret 应产生告警，got: %+v", warnings)

	cfg.App.Secret = "not-empty"
	warnings, err = cfg.validate()
	require.NoError(t, err, "非空 secret 的配置应通过校验")
	for _, w := range warnings {
		assert.NotContains(t, w.Message, "secret 为空", "非空 secret 不应告警")
	}
}

// TestValidateWarnsOnEmptyEncryptionKey 空 [app].encryption_key 的早期暴露：
// 配置照常通过校验（留空 = 不启用凭证加密，不报错），但校验期返回告警；
// encryption_key 非空时不告警。
func TestValidateWarnsOnEmptyEncryptionKey(t *testing.T) {
	cfg := &ProjectConfig{}
	cfg.App.Secret = "not-empty" // 免受空 secret 告警干扰（该告警另有专项用例）
	warnings, err := cfg.validate()
	require.NoError(t, err, "空 encryption_key 不应使校验失败")
	var found bool
	for _, w := range warnings {
		if strings.Contains(w.Message, "encryption_key") && strings.Contains(w.Message, "凭证") {
			found = true
			assert.NotEmpty(t, w.Keys, "空 encryption_key 告警应点名配置键")
		}
	}
	assert.True(t, found, "空 encryption_key 应产生告警，got: %+v", warnings)

	cfg.App.EncryptionKey = "not-empty"
	warnings, err = cfg.validate()
	require.NoError(t, err, "非空 encryption_key 的配置应通过校验")
	for _, w := range warnings {
		assert.NotContains(t, w.Message, "encryption_key 为空", "非空 encryption_key 不应告警")
	}
}

// TestEnvClass 环境标识归类：大小写不敏感查合法取值表；未配置、空串与
// 不在表内的取值（拼错、带空白）一律归为未识别。（原 env_test.go 用例，
// env_test.go 被环境变量覆盖机制用例占用后回植于此。）
func TestEnvClass(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want EnvKind
	}{
		{"prod", EnvProd},
		{"Production", EnvProd},
		{"local", EnvLocal},
		{"Localhost", EnvLocal},
		{"test", EnvTest},
		{"QA", EnvTest},
		{"", EnvUnrecognized},
		{"dev", EnvUnrecognized},
		{"staging", EnvUnrecognized},
		{"prodn", EnvUnrecognized},
		{" prod", EnvUnrecognized},
	} {
		assert.Equal(t, tc.want, EnvClass(tc.env), "env=%q", tc.env)
	}
}

// TestEnvKindProdForm 生产形态判定：只有显式识别为本地或测试才不是生产形态。
func TestEnvKindProdForm(t *testing.T) {
	assert.False(t, EnvLocal.ProdForm())
	assert.False(t, EnvTest.ProdForm())
	assert.True(t, EnvProd.ProdForm())
	assert.True(t, EnvUnrecognized.ProdForm())
}

// TestKnownEnvsSingleAuthority 合法取值表钉死：环境判定与出厂密钥拦截共用
// 这一份，增删取值必须有意识地改这里。
func TestKnownEnvsSingleAuthority(t *testing.T) {
	assert.Equal(t, map[string]EnvKind{"prod": EnvProd, "production": EnvProd, "local": EnvLocal, "localhost": EnvLocal, "test": EnvTest, "qa": EnvTest}, knownEnvs)
}
