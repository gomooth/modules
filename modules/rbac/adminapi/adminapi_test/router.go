// Package adminapitest rbac 管理面 HTTP 层测试骨架：真实守卫链路由——
// 注入登录用户 + middleware.PermCheck + 四个域 Register，断言走接口
// 状态码与业务码而非 DAO 直查。
// 骨架跳过 JWT 是有意的：认证不在 rbac 范围，登录用户由测试直接注入，
// 权限校验（rbac 守卫职责）走真实链路。
package adminapitest

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/httpcontext"

	"server-api/modules/rbac/adminapi/departments"
	"server-api/modules/rbac/adminapi/menus"
	"server-api/modules/rbac/adminapi/permissions"
	"server-api/modules/rbac/adminapi/roles"
	"server-api/modules/rbac/internal/middleware"
)

// InjectUser 登录用户注入件：把 userID 写进 httpcontext（userID=0 模拟
// 未登录，不注入）。守卫链骨架与用例自挂的临时路由共用。
func InjectUser(userID uint) gin.HandlerFunc {
	return func(c *gin.Context) {
		if userID > 0 {
			c.Set(httpcontext.ContextKey, httpcontext.NewContext(
				httpcontext.WithUser(&httpcontext.User{ID: userID, Account: "rbac-http-test"}),
			))
		}
	}
}

// NewRouter 构造管理面 rbac 路由：/admin/rbac 组 + 注入 userID 的登录用户
// （userID=0 模拟未登录）+ PermCheck + 四个域 Register。
func NewRouter(userID uint) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/admin/rbac", InjectUser(userID), middleware.PermCheck())
	permissions.Register(g)
	roles.Register(g)
	menus.Register(g)
	departments.Register(g)
	return r
}

// Do 发起 HTTP 请求，返回状态码与响应体。
func Do(r *gin.Engine, method, path string, body any) (int, string) {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

// ResBody 错误通道响应体通用形态（{"code","message"}）。
type ResBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}
