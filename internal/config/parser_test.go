package config

import (
	"strings"
	"testing"
)

func TestValidate_DuplicateConnectName(t *testing.T) {
	cfg := &ProjectConfig{}
	cfg.Data.Persistent.Enabled = true
	cfg.Data.Persistent.Connects = []dBConnectConfig{
		{Name: "platform", Driver: "sqlite", Dsn: "a.db"},
		{Name: "platform", Driver: "sqlite", Dsn: "b.db"},
	}

	err := cfg.validate()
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

	err := cfg.validate()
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

	if err := cfg.validate(); err != nil {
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

	if err := cfg.validate(); err != nil {
		t.Fatalf("expected nil when persistent disabled, got: %v", err)
	}
}

// TestValidate_IsolationIllegalValue 非法 isolation 取值必须报错——用例刻意
// 保持持久化禁用（零值）：钉死校验落位在「持久化未启用提前返回」守卫之前，
// 否则 storage 禁用态下非法值静默放行（校验落位陷阱）。
func TestValidate_IsolationIllegalValue(t *testing.T) {
	cfg := &ProjectConfig{} // Data.Persistent.Enabled 零值 = false
	cfg.Server.Admin.Isolation = "banana"

	err := cfg.validate()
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
	if err := cfg.validate(); err != nil {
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
	err := cfg.validate()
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
	cfg, err := ParseConfig([]byte(raw))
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
	err := cfg.validate()
	if err == nil {
		t.Fatal("非法 session_mode 应报错")
	}
	if !strings.Contains(err.Error(), "session_mode") {
		t.Fatalf("错误应点名配置项, got: %v", err)
	}

	for _, ok := range []string{"", "stateless", "stateful"} {
		c := &ProjectConfig{}
		c.App.SessionMode = ok
		if err := c.validate(); err != nil {
			t.Fatalf("合法取值 %q 应放行, got: %v", ok, err)
		}
	}
}

// TestParseLegacyRetiredKeysTolerated 存量配置兼容钉子：已退役键
// （redis 池参数 idle/active/wait/connect_timeout、[server.openapi.cache] 段）
// 在旧配置文件中存在时解析不报错（未知键静默忽略——移除字段不得使
// 存量配置启动失败）。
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

[server.openapi]
addr = "0.0.0.0:8002"

	[server.openapi.cache]
	enabled = false
	addr = "127.0.0.1:6379"
	auth = ""
	db = 4
`
	cnf, err := ParseConfig([]byte(toml))
	if err != nil {
		t.Fatalf("存量配置带已退役键解析不应报错: %v", err)
	}
	if !cnf.Data.Redis.Enabled {
		t.Fatal("主键应照常解析生效")
	}
}

// TestValidate_DefaultSecretRejectedInProd 生产环境出厂默认 secret 拦截
// （fail-secure 防呆：默认值随 example 出厂公开，prod 不改即可伪造 JWT）；
// 非 prod 环境不拦（开箱即用形态）。
func TestValidate_DefaultSecretRejectedInProd(t *testing.T) {
	prod := &ProjectConfig{}
	prod.App.Env = "prod"
	prod.App.Secret = DefaultExampleSecret

	err := prod.validate()
	if err == nil {
		t.Fatal("prod 环境携带出厂默认 secret 应报错")
	}
	if !strings.Contains(err.Error(), "secret") {
		t.Fatalf("错误应指明 secret 项, got: %v", err)
	}

	local := &ProjectConfig{}
	local.App.Env = "local"
	local.App.Secret = DefaultExampleSecret
	if err := local.validate(); err != nil {
		t.Fatalf("非 prod 环境默认 secret 不拦（开箱即用）, got: %v", err)
	}
}

// TestValidate_DefaultSecretCaseInsensitiveProd prod 判定与 global/env.go
// 同源（大小写不敏感）：env="Prod" 绕过弱凭据闸是哑火路径。
func TestValidate_DefaultSecretCaseInsensitiveProd(t *testing.T) {
	cfg := &ProjectConfig{}
	cfg.App.Env = "Prod"
	cfg.App.Secret = DefaultExampleSecret

	if err := cfg.validate(); err == nil {
		t.Fatal("env=Prod（大小写变体）携带默认 secret 同样应被拦截")
	}
}
