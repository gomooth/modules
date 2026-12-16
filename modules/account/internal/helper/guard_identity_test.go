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

// buildUserToken 为测试用户签发 access token（供 HttpContext → JWT 验签链路解析）。
func buildUserToken(t *testing.T, user httpcontext.User) string {
	t.Helper()

	secret := []byte(global.Config().App.Secret)
	tk, err := jwt.NewTokenBuilder(secret, user).Build()
	if err != nil {
		t.Fatal(err)
	}
	tokenStr, err := tk.ToString(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return tokenStr
}

// TestAuditIdentitySetterStrongestRole 身份注入取最强角色：种子管理员
// roles=[user,super]，审计行应记 super（管理操作记 user 是语义失真）；
// 空角色链路 role 留空。
func TestAuditIdentitySetterStrongestRole(t *testing.T) {
	tokenStr := buildUserToken(t, httpcontext.User{
		ID:      1,
		Account: "admin",
		Name:    "boss",
		Roles:   []httpcontext.IRole{attr.RoleUser, attr.RoleSuper},
	})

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

// TestAuditIdentitySetterInjectsActor 链尾同时把操作者注入请求 ctx（领域审计
// 契约）：受保护路由的 handler 内 ActorFrom 取到的操作者与审计身份同源
// （UserID/Account 同身份、IP 取客户端地址）——业务代码在 service 层由此拿到
// 操作者，供 audit.Emit 缺省补全。
func TestAuditIdentitySetterInjectsActor(t *testing.T) {
	tokenStr := buildUserToken(t, httpcontext.User{
		ID:      7,
		Account: "actor@t.com",
		Roles:   []httpcontext.IRole{attr.RoleUser},
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	// 身份段真实链序：HttpContext 注入 → JWT 验签写用户 → 链尾 setter
	router.Use(
		pkgmw.HttpContext(),
		pkgmw.JWTWith([]byte(global.Config().App.Secret), attr.NewRole),
		auditIdentitySetter(),
	)
	var got sharedaudit.Actor
	var ok bool
	router.GET("/protected", func(c *gin.Context) {
		got, ok = sharedaudit.ActorFrom(c.Request.Context())
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(tokenStr))
	req.RemoteAddr = "203.0.113.9:5678"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("受保护路由应走通 guard 链，got status %d", rec.Code)
	}
	if !ok {
		t.Fatal("受保护路由 handler 内应能从请求 ctx 取到操作者")
	}
	want := sharedaudit.Actor{UserID: 7, Account: "actor@t.com", IP: "203.0.113.9"}
	if got != want {
		t.Fatalf("Actor want %+v got %+v", want, got)
	}
}
