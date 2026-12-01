package openapiport

import (
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

func funcName(h gin.HandlerFunc) string {
	return runtime.FuncForPC(reflect.ValueOf(h).Pointer()).Name()
}

// TestOpenAPIMiddlewareChainShape 开放面自定义链形状防回归锁：机器面与
// httpserver.Setup 分叉属端口安全边界——无 CORS/XSS（机器面无浏览器
// 流量），有 TraceContext/Metrics（链路断点与打点不缺位）。新协议级
// 中间件入链属架构决策，应连带更新本断言与 setupEngine 链注释。
// 面级件（IPRateLimit/httpCache）随端口装配（原住
// account 面壳，归位后在一切面路由注册前挂载，克隆者单文件看全端口栈）。
func TestOpenAPIMiddlewareChainShape(t *testing.T) {
	require.NoError(t, testhelper.SetupTest(), "测试配置装载失败")

	gin.SetMode(gin.TestMode)
	r := gin.New()
	setupEngine(r)

	// 测试配置 http_log=true：Recovery + TraceContext + Metrics +
	// HttpContext + HttpLogger + IPRateLimit + httpCache（无 CORS/XSS——机器面）
	names := make([]string, 0, len(r.Handlers))
	for _, h := range r.Handlers {
		names = append(names, funcName(h))
	}
	require.Len(t, r.Handlers, 7, "开放面链形状: %v", names)
	assert.Contains(t, names[0], "Recovery", "第 1 环：Recovery")
	assert.Contains(t, names[1], "TraceContext", "第 2 环：TraceContext（W3C traceparent 提取/回写）")
	assert.Contains(t, names[2], "Metrics", "第 3 环：Metrics（请求计数/延迟直方图，恒挂链）")
	assert.Contains(t, names[3], "HttpContext", "第 4 环：HttpContext（gomooth 共享件，建 server span）")
	assert.Contains(t, names[4], "HttpLogger", "第 5 环：HttpLogger（http_log=true）")
	// 面级件两环：函数名随装配环境大小写不同——Redis 未启用走本地降级直通件
	// （ipRateLimit/httpCache），启用环境返回 pkg 件（IPRateLimit/HttpCache）——
	// 双候选断言消环境耦合
	assert.True(t, strings.Contains(names[5], "ipRateLimit") || strings.Contains(names[5], "IPRateLimit"),
		"第 6 环：面级 IP 限流（大小写随 Redis 启用态）: %s", names[5])
	assert.True(t, strings.Contains(names[6], "httpCache") || strings.Contains(names[6], "HttpCache"),
		"第 7 环：面级 HTTP 缓存（大小写随 Redis 启用态）: %s", names[6])

	// 机器面分叉点：无 CORS/XSS
	for _, n := range names {
		assert.NotContains(t, n, "cors", "机器面无 CORS: %s", n)
		assert.NotContains(t, n, "xss", "机器面无 XSSFilter: %s", n)
	}
}
