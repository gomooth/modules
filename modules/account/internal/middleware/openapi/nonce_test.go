package openapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
	"server-api/testhelper"
)

// TestMain 重档初始化：全签路径触碰 OpenAPP 缓存/DB 与全局 Redis（nonce
// 查重）——需要真实装配。
func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// nonceTestEnv 挂 Guard() 链 + 回声 handler + 种子 open_app，返回真实服务。
func nonceTestEnv(t *testing.T) (*httptest.Server, string, string) {
	t.Helper()

	// account 全表自建（幂等）：派生库首跑无表（「表已存在」隐式假设的先例处置）
	dao.SetupAccountTablesForTest()

	appID, secret := "nonce-test-app", "nonce-test-secret"
	db, _ := global.Database().Get("platform")
	cleanup := func() {
		db.Unscoped().Where("app_id = ?", appID).Delete(&model.OpenAPP{})
	}
	cleanup()
	t.Cleanup(cleanup)
	require.NoError(t, db.Create(&model.OpenAPP{
		AppID:     appID,
		AppSecret: secret,
		State:     attr.OpenAPPStateNormal,
	}).Error)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	// 面路由前提：端口基础链的协议级中间件（响应解析依赖 HttpContext 注入）
	router.Use(middleware.HttpContext())
	// 域组合挂载（Guard 单实现双出口同款链：SignDebug+Auth+回声 handler）
	handlers := Guard()
	handlers = append(handlers, func(c *gin.Context) {
		c.String(http.StatusOK, "biz-ok")
	})
	router.POST("/nonce-demo", handlers...)

	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	return srv, appID, secret
}

// doNonceRequest 发一条签名请求（nonce 可空=不发头，模拟缺失场景）。
func doNonceRequest(t *testing.T, srv *httptest.Server, appID, secret, nonce string) *http.Response {
	t.Helper()

	ts := fmt.Sprintf("%d", time.Now().Unix())
	body := `{"data":"x"}`
	var sign *helper.SignResult
	if nonce == "" {
		// 无 nonce：签名按服务端口径计算（空 nonce）——用例只断言前置拒绝，
		// 签名值不影响（缺 nonce 在验签之前拒绝）
		sign = helper.Sign(appID, secret, ts, "", "/nonce-demo", nil, body)
	} else {
		sign = helper.Sign(appID, secret, ts, nonce, "/nonce-demo", nil, body)
	}

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/nonce-demo", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("App-Id", appID)
	req.Header.Set("Api-Version", helper.Version)
	req.Header.Set("Sign-Type", "sha1")
	req.Header.Set("Timestamp", ts)
	req.Header.Set("Sign", sign.Signature)
	if nonce != "" {
		req.Header.Set("Nonce", nonce)
	}

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// TestAuthNonceRequired 全签路径缺 Nonce：401 + 专用码（非笼统 SignError）。
func TestAuthNonceRequired(t *testing.T) {
	srv, appID, secret := nonceTestEnv(t)

	resp := doNonceRequest(t, srv, appID, secret, "")
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assert.Equal(t, "11012", resp.Header.Get("Error-Code"), "缺 nonce 应用专用码 11012")
}

// TestAuthNonceReplayRejected 同签名请求原样重放：首次 200、第二次 401+11013
// （nonce 已用——重放窗口封口的核心断言）。
func TestAuthNonceReplayRejected(t *testing.T) {
	skipWithoutAppCache(t)
	srv, appID, secret := nonceTestEnv(t)
	nonce := fmt.Sprintf("nonce-%d-%d", time.Now().UnixNano(), time.Now().UnixMilli())

	resp1 := doNonceRequest(t, srv, appID, secret, nonce)
	require.Equal(t, http.StatusOK, resp1.StatusCode, "首次签名请求应放行")

	resp2 := doNonceRequest(t, srv, appID, secret, nonce)
	assert.Equal(t, http.StatusUnauthorized, resp2.StatusCode, "原样重放应被拒绝")
	assert.Equal(t, "11013", resp2.Header.Get("Error-Code"), "重放应用专用码 11013")
}

// TestNonceGuardSeen Redis 查重：首见 true、重复 false、TTL 到期后复见 true。
func TestNonceGuardSeen(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	g := newNonceGuardWith(client)
	ctx := context.Background()

	assert.True(t, g.seen(ctx, "app", "n1"), "首见应放行")
	assert.False(t, g.seen(ctx, "app", "n1"), "重复应拒绝")
	assert.True(t, g.seen(ctx, "app", "n2"), "不同 nonce 应放行")

	mr.FastForward(12 * time.Minute)
	assert.True(t, g.seen(ctx, "app", "n1"), "TTL 到期后同 nonce 应复见放行")
}

// TestNonceGuardRedisErrFailOpen Redis 故障：seen 放行（true）不 panic。
func TestNonceGuardRedisErrFailOpen(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	g := newNonceGuardWith(client)
	assert.True(t, g.seen(context.Background(), "app", "n1"))

	mr.Close()
	assert.True(t, g.seen(context.Background(), "app", "n1"),
		"Redis 故障期应放行（fail-open）")
}

// TestNonceGuardMemorySeen 内存降级路径（Redis 未启用=clone 开箱默认）：
// 首见/重复/到期复见/懒清扫（时钟注入）。
func TestNonceGuardMemorySeen(t *testing.T) {
	g := newNonceGuardWith(nil)
	require.NotNil(t, g.seenMem)

	ctx := context.Background()
	assert.True(t, g.seen(ctx, "app", "m1"), "首见应放行")
	assert.False(t, g.seen(ctx, "app", "m1"), "重复应拒绝")
	assert.True(t, g.seen(ctx, "app", "m2"), "不同 nonce 应放行")

	// 到期复见：时钟快进 12min（TTL 11min）
	base := time.Now()
	g.nowFn = func() time.Time { return base.Add(12 * time.Minute) }
	assert.True(t, g.seen(ctx, "app", "m1"), "TTL 到期后应复见放行")

	// 懒清扫：注入时钟回基线灌满超容量条目，再快进触发清扫缩容
	g.nowFn = func() time.Time { return base }
	for i := 0; i < nonceSeenSetMemCap+2; i++ {
		g.seen(ctx, "app", fmt.Sprintf("fill-%d", i))
	}
	assert.Greater(t, len(g.seenMem), nonceSeenSetMemCap, "灌满后应超容量触发线")

	g.nowFn = func() time.Time { return base.Add(12 * time.Minute) }
	g.seen(ctx, "app", "sweep-trigger")
	assert.Less(t, len(g.seenMem), 100, "清扫应清掉过期条目缩容")
}

// TestAuthWithoutSignSkipsSignHeaderRequirement 轻链（无签名端点）不得
// 强制 Sign 头（曾经 Validate 在 withoutSign 分支之前——「无签名端点」
// 实际必须携带 Sign 头，行为矛盾）；其余头（App-Id/版本/类型/时间戳）
// 仍必填。
func TestAuthWithoutSignSkipsSignHeaderRequirement(t *testing.T) {
	skipWithoutAppCache(t)
	dao.SetupAccountTablesForTest()
	appID, secret := "nosign-test-app", "nosign-test-secret"
	db, _ := global.Database().Get("platform")
	cleanup := func() {
		db.Unscoped().Where("app_id = ?", appID).Delete(&model.OpenAPP{})
	}
	cleanup()
	t.Cleanup(cleanup)
	require.NoError(t, db.Create(&model.OpenAPP{
		AppID:     appID,
		AppSecret: secret,
		State:     attr.OpenAPPStateNormal,
	}).Error)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.HttpContext())
	handlers := GuardWithoutSign()
	handlers = append(handlers, func(c *gin.Context) { c.String(http.StatusOK, "biz-ok") })
	router.POST("/nosign-demo", handlers...)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	ts := fmt.Sprintf("%d", time.Now().Unix())
	newReq := func(withSign bool) *http.Request {
		body := `{"data":"x"}`
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/nosign-demo", strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("App-Id", appID)
		req.Header.Set("Api-Version", helper.Version)
		req.Header.Set("Sign-Type", "sha1")
		req.Header.Set("Timestamp", ts)
		if withSign {
			sign := helper.Sign(appID, secret, ts, "", "/nosign-demo", nil, body)
			req.Header.Set("Sign", sign.Signature)
		}
		return req
	}

	// 无 Sign 头 → 放行（其余头齐）
	resp, err := http.DefaultClient.Do(newReq(false))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusOK, resp.StatusCode, "轻链无 Sign 头应放行（不带签名校验的端点）")

	// 缺 App-Id → 仍拒（其余头必填语义不变）
	req := newReq(true)
	req.Header.Del("App-Id")
	resp2, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp2.Body.Close() }()
	assert.Equal(t, http.StatusBadRequest, resp2.StatusCode, "轻链仍要求 App-Id（MissRequired 400 口径）")
}

// TestNonceGuardSharedInstance Guard() 各链的查重器共享单例：auth 中
// newNonceGuard 每次构造新实例（Redis 形态键空间天然共享无碍；内存
// 降级形态查重集按路由组碎片化——同 nonce 跨组重放可过）。共享单例
// 后内存集跨链生效；注入缝 newNonceGuardWith 仍产独立实例（既有内存
// 语义用例不撞单例态）。
func TestNonceGuardSharedInstance(t *testing.T) {
	// 单例复位缝：本用例写入共享态（Redis 键/内存条目），复位防跨用例
	// 与复跑迭代的单例形态漂移
	t.Cleanup(resetNonceGuardForTest)

	g1, g2 := newNonceGuard(), newNonceGuard()
	assert.Same(t, g1, g2, "Guard() 各链的查重器应共享单例")

	// 行为级：共享集跨「链」生效（nonce 取纳秒唯一值，复跑迭代不串）
	nonce := fmt.Sprintf("shared-probe-%d", time.Now().UnixNano())
	ctx := context.Background()
	assert.True(t, g1.seen(ctx, "shared-app", nonce), "首见放行")
	assert.False(t, g2.seen(ctx, "shared-app", nonce), "跨链重放应拒绝（共享查重集）")
}
