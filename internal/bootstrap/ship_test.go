// ship_test.go 验证 attachShipHandler 装配接线：日志管道建好后桥接
// handler 挂进日志器扇出槽，global.Release 按 LIFO 先摘槽（远端不再收到）
// 再由 telemetry.Shutdown flush 尾批——注册顺序镜像 initialize
// （先注册 Shutdown、后挂槽）。
package bootstrap

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/logger"
	"server-api/internal/telemetry"
	"server-api/testhelper"
)

// TestAttachShipHandlerForwardsAndFlushesOnRelease 端到端：Ship 开（明文
// http:// 假端点）→ Init 建管道 → 注册 Shutdown → 挂槽 → 默认日志器写
// 探针 → Release 后端点收到 POST /v1/logs 且 body 含探针；Release 后再写
// 一条，请求数不变（摘槽生效）。
func TestAttachShipHandlerForwardsAndFlushesOnRelease(t *testing.T) {
	require.NoError(t, testhelper.SetupTest())

	var mu sync.Mutex
	var paths []string
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		paths = append(paths, r.URL.Path)
		bodies = append(bodies, body)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	ship := logger.LogShipConfig{Enabled: true, Endpoint: srv.URL, Level: "debug"}
	origMetrics := config.Current().App.Metrics
	origShip := config.Current().App.Log.Ship
	config.Current().App.Trace = config.Trace{Enabled: false}
	config.Current().App.Metrics = config.Metrics{Enabled: false}
	config.Current().App.Log.Ship = ship

	origDefault := slog.Default()
	t.Cleanup(func() {
		logger.SetShipHandler(nil)
		slog.SetDefault(origDefault)
		global.ResetForTest()
		telemetry.Reset()
		// TestMain 装配的 trace provider 被本用例的 Release 链 Shutdown
		// （Release 是产品语义），按包内先例重建，保后续用例 span 断言可用
		config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 1}
		config.Current().App.Metrics = origMetrics
		config.Current().App.Log.Ship = origShip
		if err := telemetry.Init(); err != nil {
			t.Errorf("用例后重建 trace provider 失败（后续 span 断言将失效）: %v", err)
		}
	})

	// 镜像 initialize 的装配顺序：先注册 telemetry.Shutdown，再挂槽——
	// Release LIFO 才是先摘槽、后 flush
	require.NoError(t, telemetry.Init())
	global.RegisterRelease(telemetry.Shutdown)
	attachShipHandler()

	l := logger.New(logger.LogConfig{
		Dir:   t.TempDir(),
		Level: "debug",
		Ship:  ship,
	}, "ship-test")
	slog.SetDefault(l)
	slog.Info("boot ship probe")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	require.NoError(t, global.Release(ctx))

	mu.Lock()
	require.NotEmpty(t, paths, "Release flush 后端点应收到导出请求")
	lastPath, lastBody := paths[len(paths)-1], bodies[len(bodies)-1]
	count := len(paths)
	mu.Unlock()
	assert.Equal(t, "/v1/logs", lastPath, "导出应落 OTLP 缺省 collector 口")
	assert.Contains(t, string(lastBody), "boot ship probe", "flush 的尾批应含探针记录")

	slog.Info("after release")
	mu.Lock()
	defer mu.Unlock()
	assert.Len(t, paths, count, "Release 摘槽后远端不应再收到记录")
}
