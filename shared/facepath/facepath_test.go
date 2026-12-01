package facepath

import (
	"strings"
	"testing"

	"server-api/internal/config"
)

// setIsolation 直改 Current 内存态的隔离模式（纯单测档零值安全），用例结束复位。
func setIsolation(t *testing.T, user, admin, openapi string) {
	t.Helper()
	c := config.Current()
	oldUser, oldAdmin, oldOpen := c.Server.User.Isolation, c.Server.Admin.Isolation, c.Server.OpenAPI.Isolation
	c.Server.User.Isolation, c.Server.Admin.Isolation, c.Server.OpenAPI.Isolation = user, admin, openapi
	t.Cleanup(func() {
		c.Server.User.Isolation, c.Server.Admin.Isolation, c.Server.OpenAPI.Isolation = oldUser, oldAdmin, oldOpen
	})
}

// TestPrefix 缺省模式：admin/user=path（含端口段）、openapi=domain（无端口段）；
// 模块段恒存在。
func TestPrefix(t *testing.T) {
	setIsolation(t, "", "", "")
	cases := []struct{ port, module, want string }{
		{"admin", "audit", "/admin/audit"},
		{"user", "account", "/user/account"},
		{"openapi", "account", "/account"},
	}
	for _, c := range cases {
		if got := Prefix(c.port, c.module); got != c.want {
			t.Errorf("Prefix(%q, %q) = %q, want %q", c.port, c.module, got, c.want)
		}
	}
}

// TestPrefixDomainOverride 显式 domain：admin 端口去端口段（模块段仍在）。
func TestPrefixDomainOverride(t *testing.T) {
	setIsolation(t, "", "domain", "")
	if got := Prefix("admin", "audit"); got != "/audit" {
		t.Errorf("admin 显式 domain 应无端口段, got %q", got)
	}
}

// TestPrefixPathOverride 显式 path：openapi 端口加端口段。
func TestPrefixPathOverride(t *testing.T) {
	setIsolation(t, "", "", "path")
	if got := Prefix("openapi", "account"); got != "/openapi/account" {
		t.Errorf("openapi 显式 path 应含端口段, got %q", got)
	}
}

// TestPrefixUnknownPort 未知端口名 panic 并点名端口与合法值
// （求值发生在路由挂载期即启动期——生成器笔误 fail-fast）。
func TestPrefixUnknownPort(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("未知端口应 panic")
		}
		msg, _ := r.(string)
		if !strings.Contains(msg, "未知端口") || !strings.Contains(msg, "ftp") {
			t.Fatalf("panic 信息应点名端口与合法值, got: %v", r)
		}
	}()
	Prefix("ftp", "x")
}
