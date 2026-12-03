package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProtectedRouteMark(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/protected", nil)

	ProtectedRouteMark(c)

	assert.True(t, c.GetBool(ProtectedRouteKey), "标记环执行后应写入受保护路由标记")
	assert.False(t, c.IsAborted(), "标记环不应中止后续处理链")
}

func TestRouteGuardedDetectsMarkRing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	var seen []bool
	r.Use(func(c *gin.Context) {
		seen = append(seen, RouteGuarded(c))
		c.Next()
	})
	r.GET("/protected", ProtectedRouteMark, func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	r.GET("/public", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	for _, path := range []string{"/protected", "/public", "/missing"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	}

	require.Len(t, seen, 3)
	assert.Equal(t, []bool{true, false, false}, seen)
}
