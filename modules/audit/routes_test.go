package audit_test

import (
	"testing"

	"github.com/gin-gonic/gin"

	"server-api/internal/config"
	"server-api/modules/audit"
	"server-api/shared/facepath"
	"server-api/testhelper"
)

// TestRoutePrefixFollowsIsolation 路由前缀随端口隔离模式迁移（无字面量回退）：
// path 模式 = /admin/audit/audits；domain 模式 = /audit/audits；enabled=false
// 时门控闭包不注册查询路由。
func TestRoutePrefixFollowsIsolation(t *testing.T) {
	testhelper.SetupTest()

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
	cfg.Server.Admin.Isolation = "domain"
	if !routes()[facepath.Prefix("admin", "audit")+"/audits"] {
		t.Fatal("domain 模式应含 /audit/audits（facepath 求值，非字面量）")
	}
	if routes()["/admin/audit/audits"] {
		t.Fatal("domain 模式不应残留 path 形态字面量")
	}
	cfg.Server.Admin.Audit.Enabled = false
	if len(routes()) != 0 {
		t.Fatal("enabled=false 门控闭包不注册路由")
	}
}
