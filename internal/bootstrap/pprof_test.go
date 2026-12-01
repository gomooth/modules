package bootstrap

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPProfEndpoints 验证 pprof mux 的端点可用（goroutineleak
// 检查需 pprof 端点，此前未挂载）。
func TestPProfEndpoints(t *testing.T) {
	mux := newPProfMux()

	for _, path := range []string{"/debug/pprof/", "/debug/pprof/goroutine", "/debug/pprof/heap"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, "GET %s 应 200", path)
	}

	// Go 1.27 的 goroutineleak profile 端点（GA）
	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/goroutineleak", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code, "goroutineleak 端点应可用")
}
