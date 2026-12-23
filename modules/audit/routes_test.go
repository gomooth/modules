package audit_test

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/registry"
	"server-api/modules/audit"
	"server-api/shared/facepath"
	"server-api/testhelper"
)

// TestRoutePrefixFollowsIsolation 路由前缀随端口隔离模式迁移（无字面量回退）：
// path 模式 = /admin/audit/audits；domain 模式 = /audit/audits；enabled=false
// 时门控闭包不注册查询路由。
func TestRoutePrefixFollowsIsolation(t *testing.T) {
	require.NoError(t, testhelper.SetupTest())
	// 登记态随用例还原（复跑幂等）——整清理由同 migrate_test.go：ResetForTest
	// 清全部登记面，AdminAPIRegister 每次重登记豁免三元组；登记在 SetupTest
	// 之后即无条件复原，用例中途 Fatal 不再跳过清理
	t.Cleanup(registry.ResetForTest)

	cfg := config.Current()
	oldEnabled := cfg.Server.Admin.Audit.Enabled
	oldIso := cfg.Server.Admin.Isolation
	t.Cleanup(func() {
		cfg.Server.Admin.Audit.Enabled = oldEnabled
		cfg.Server.Admin.Isolation = oldIso
	})

	routes := func() map[string]bool {
		gin.SetMode(gin.TestMode)
		r := gin.New()
		// 直调门控闭包（内部门控被删时 enabled=false 断言应能抓到回归）
		audit.AdminAPIRegister(r)
		out := map[string]bool{}
		for _, rt := range r.Routes() {
			out[rt.Path] = true
		}
		return out
	}

	cfg.Server.Admin.Audit.Enabled = true
	cfg.Server.Admin.Isolation = ""
	if !routes()[facepath.Prefix("admin", "audit")+"/audits"] {
		t.Fatal("path 缺省模式应含 /admin/audit/audits")
	}
	// 领域审计域三端点同组挂载（同门控、同 facepath 前缀）
	for _, suffix := range []string{"/domain-audits", "/domain-audits/facets", "/domain-audits/export"} {
		if !routes()[facepath.Prefix("admin", "audit")+suffix] {
			t.Fatalf("path 缺省模式应含 %s", suffix)
		}
	}
	cfg.Server.Admin.Isolation = "domain"
	if !routes()[facepath.Prefix("admin", "audit")+"/audits"] {
		t.Fatal("domain 模式应含 /audit/audits（facepath 求值，非字面量）")
	}
	if !routes()[facepath.Prefix("admin", "audit")+"/domain-audits/export"] {
		t.Fatal("domain 模式应含 /audit/domain-audits/export（facepath 求值，非字面量）")
	}
	if routes()["/admin/audit/domain-audits/export"] {
		t.Fatal("domain 模式不应残留 path 形态字面量")
	}
	if routes()["/admin/audit/audits"] {
		t.Fatal("domain 模式不应残留 path 形态字面量")
	}
	cfg.Server.Admin.Audit.Enabled = false
	if len(routes()) != 0 {
		t.Fatal("enabled=false 门控闭包不注册路由")
	}
}
