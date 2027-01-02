package stream_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	fwmod "github.com/gomooth/framework/module"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/registry"
	"server-api/modules/account"
	"server-api/modules/example/adminapi"
)

// facadeStub 管理端 guard 链替身：AdminGuard 返回空链，让范本端点的帧字节可直接打到
// （形态照 modules/example/internal/core/facade_stub_test.go：包级 account.Facade 即测试换点）。
type facadeStub struct{ fwmod.Facade }

func (s *facadeStub) UserGuard() []gin.HandlerFunc              { return nil }
func (s *facadeStub) AdminGuard() []gin.HandlerFunc             { return nil }
func (s *facadeStub) OpenapiAuth() []gin.HandlerFunc            { return nil }
func (s *facadeStub) OpenapiAuthWithoutSign() []gin.HandlerFunc { return nil }
func (s *facadeStub) ParseOpenAPP(_ context.Context) (account.OpenAPPBrief, error) {
	return account.OpenAPPBrief{}, nil
}
func (s *facadeStub) UserBriefs(_ context.Context, _ ...int64) ([]account.UserBrief, error) {
	return nil, nil
}
func (s *facadeStub) HasAnyRole(_ context.Context, _ int64, _ ...string) (bool, error) {
	return false, nil
}
func (s *facadeStub) RoleName(_ uint8) string { return "user" }

// newDemoServer 面壳 Register + 真实 HTTP 服务：替身 guard、协议级 HttpContext、豁免登记。
func newDemoServer(t *testing.T) *httptest.Server {
	t.Helper()
	t.Cleanup(registry.ResetForTest)
	old := account.Facade
	account.Facade = &facadeStub{}
	t.Cleanup(func() { account.Facade = old })
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.HttpContext())
	adminapi.Register(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, srv *httptest.Server, path string, headers map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	require.NoError(t, err)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := srv.Client().Do(req)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp, string(body)
}

// TestStreamDemoFrames 四头可达 + 帧字节逐字相等（真实 HTTP 链路）。
func TestStreamDemoFrames(t *testing.T) {
	srv := newDemoServer(t)
	resp, body := get(t, srv, "/admin/example/stream/demo?count=2", nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "text/event-stream; charset=utf-8", resp.Header.Get("Content-Type"))
	assert.Equal(t, "no-cache", resp.Header.Get("Cache-Control"))
	assert.Equal(t, "keep-alive", resp.Header.Get("Connection"))
	assert.Equal(t, "no", resp.Header.Get("X-Accel-Buffering"))
	assert.Equal(t, ": connected\n\nid: 1\nevent: tick\ndata: {\"seq\":1}\n\nid: 2\nevent: tick\ndata: {\"seq\":2}\n\nevent: end\ndata: {}\n\n", body)
}

// TestStreamDemoResume 续传：Last-Event-ID 头与 query after 等价，从游标之后续推。
func TestStreamDemoResume(t *testing.T) {
	want := ": connected\n\nid: 3\nevent: tick\ndata: {\"seq\":3}\n\nevent: end\ndata: {}\n\n"
	srv := newDemoServer(t)
	_, body := get(t, srv, "/admin/example/stream/demo?count=3", map[string]string{"Last-Event-ID": "2"})
	assert.Equal(t, want, body)
	_, body = get(t, srv, "/admin/example/stream/demo?count=3&after=2", nil)
	assert.Equal(t, want, body)
}

// TestStreamDemoBadCount 非法 count 在写头前拒绝：400 JSON，不进事件流——请求带真实
// EventSource 必带的 Accept，证明「豁免路由 + 参数不过」组合下仍是 JSON 400。
func TestStreamDemoBadCount(t *testing.T) {
	srv := newDemoServer(t)
	for _, q := range []string{"count=0", "count=abc", "count=11"} {
		resp, body := get(t, srv, "/admin/example/stream/demo?"+q, map[string]string{"Accept": "text/event-stream"})
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, q)
		assert.True(t, strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json"), q)
		assert.NotContains(t, body, "event:", q)
	}
}

// TestStreamDemoRESTFulIgnoreRegistered 豁免登记在面壳挂载相位（守护测试锚：docs/notes.md）。
func TestStreamDemoRESTFulIgnoreRegistered(t *testing.T) {
	t.Cleanup(registry.ResetForTest)
	gin.SetMode(gin.TestMode)
	adminapi.Register(gin.New())
	assert.Contains(t, registry.RESTFulIgnores(registry.PortAdmin), registry.RESTFulIgnore{
		Port: registry.PortAdmin, Method: http.MethodGet, Path: "/admin/example/stream/demo",
	})
}
