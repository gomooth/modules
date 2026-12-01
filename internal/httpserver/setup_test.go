package httpserver

import (
	"reflect"
	"runtime"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

func funcName(h gin.HandlerFunc) string {
	return runtime.FuncForPC(reflect.ValueOf(h).Pointer()).Name()
}

// TestSetupMiddlewareChainShape Setup 链形状防回归锁：基础链次序是端口安全
// 边界（链注释「顺序不要随意调整」），新协议级中间件入链属架构决策，
// 应连带更新本断言与链注释。
func TestSetupMiddlewareChainShape(t *testing.T) {
	testhelper.SetupTest()

	gin.SetMode(gin.TestMode)
	r := gin.New()
	Setup(r, "user")

	// 测试配置 http_log=true：Recovery + CORS + XSSFilter + TraceContext +
	// Metrics + HttpContext + HttpLogger（gin.New 引擎无默认 logger/recovery；
	// HttpLogger 随 [app].log.http_log 门控）
	names := make([]string, 0, len(r.Handlers))
	for _, h := range r.Handlers {
		names = append(names, funcName(h))
	}
	require.Len(t, r.Handlers, 7, "基础链形状: %v", names)
	assert.Contains(t, names[0], "Recovery", "第 1 环：Recovery")
	assert.Contains(t, names[1], "cors", "第 2 环：CORS（gin-contrib/cors，经 httpserver.CORS 包装）")
	assert.Contains(t, names[2], "xss", "第 3 环：XSSFilter（gomooth xss，经 httpserver.XSSFilter 包装）")
	assert.Contains(t, names[3], "TraceContext", "第 4 环：TraceContext（W3C traceparent 提取/回写，须早于 HttpContext 建链）")
	assert.Contains(t, names[4], "Metrics", "第 5 环：Metrics（请求计数/延迟直方图，恒挂链——关 metrics 时 instrument 为 noop）")
	assert.Contains(t, names[5], "HttpContext", "第 6 环：HttpContext（gomooth 共享件）")
	assert.Contains(t, names[6], "HttpLogger", "第 7 环：HttpLogger（http_log=true）")
}
