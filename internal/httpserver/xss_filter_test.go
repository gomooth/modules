package httpserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

func TestXSSFilterLeavesInputUntouched(t *testing.T) {
	require.NoError(t, testhelper.SetupTest()) // XSSFilter 读 global.Env()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(XSSFilter())
	var gotBody, gotQuery string
	r.POST("/x", func(c *gin.Context) { b, _ := io.ReadAll(c.Request.Body); gotBody = string(b); c.Status(http.StatusOK) })
	r.GET("/q", func(c *gin.Context) { gotQuery = c.Query("k"); c.Status(http.StatusOK) })

	body := `{"nickname":"Tom & Jerry \"BOB\" O'Brien","expr":"1 < 2 && 3 > 2"}`
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, body, gotBody, "JSON 入参应逐字到达处理器")

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/q?k=a%26b%3Cc", nil))
	assert.Equal(t, "a&b<c", gotQuery, "查询参数应逐字到达处理器")
}
