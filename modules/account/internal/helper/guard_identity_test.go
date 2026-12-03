package helper

import (
	pkgmw "github.com/gomooth/pkg/http/middleware"

	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/pkg/http/jwt"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	sharedaudit "server-api/shared/audit"
)

// TestAuditIdentitySetterStrongestRole 身份注入取最强角色：种子管理员
// roles=[user,super]，审计行应记 super（管理操作记 user 是语义失真）；
// 空角色链路 role 留空。
func TestAuditIdentitySetterStrongestRole(t *testing.T) {
	secret := []byte(global.Config().App.Secret)
	tk, err := jwt.NewTokenBuilder(secret, httpcontext.User{
		ID:      1,
		Account: "admin",
		Name:    "boss",
		Roles:   []httpcontext.IRole{attr.RoleUser, attr.RoleSuper},
	}).Build()
	if err != nil {
		t.Fatal(err)
	}
	tokenStr, err := tk.ToString(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	run := func() sharedaudit.Identity {
		gin.SetMode(gin.TestMode)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(tokenStr))
		c.Request = req
		// 真实链序前置（生产链：HttpContext 注入 → JWT 验签写用户 → setter
		// 复用已解析身份——零二次验签）
		pkgmw.HttpContext()(c)
		pkgmw.JWTWith([]byte(global.Config().App.Secret), attr.NewRole)(c)
		auditIdentitySetter()(c)
		if v, ok := c.Get(sharedaudit.IdentityKey); ok {
			if id, ok := v.(sharedaudit.Identity); ok {
				return id
			}
		}
		return sharedaudit.Identity{}
	}

	id := run()
	if id.UserID != 1 {
		t.Fatalf("UserID want 1 got %d", id.UserID)
	}
	if id.Role != "super" {
		t.Fatalf("Role 应取最强角色 super（roles=[user,super]），got %q", id.Role)
	}
	if id.Account != "admin" {
		t.Fatalf("Account 应回填（pkg v0.7.2 GetUser 修复），got %q", id.Account)
	}
}
