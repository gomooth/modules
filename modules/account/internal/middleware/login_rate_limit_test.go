package middleware

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
)

// 登录限流（防爆破）行为测试。纯单测：内存态改
// config.Current() 的 user 端口 rate_limit 段（零值配置即构造，不读配置文件），
// 指针字段 Enabled 保存/恢复原指针值防泄漏污染（testing-standard 全局态清理）。
// 429/响应头断言一律走 httptest.NewServer 真实请求（Recorder 不冻结头图）。

// setLoginRateLimitConfig 内存态改 user 端口 rate_limit 段 + t.Cleanup 复位。
func setLoginRateLimitConfig(t *testing.T, enabled *bool, ip, acct int64) {
	t.Helper()

	section := &config.Current().Server.User.RateLimit
	savedEnabled, savedIP, savedAcct := section.Enabled, section.IPPerMinute, section.AccountPerMinute
	t.Cleanup(func() {
		section.Enabled = savedEnabled
		section.IPPerMinute = savedIP
		section.AccountPerMinute = savedAcct
	})

	section.Enabled = enabled
	section.IPPerMinute = ip
	section.AccountPerMinute = acct
}

// newLoginRateTestRouter 挂两级登录限流 + /tokens 回声 handler（绑定完整
// JSON body 后原样回显——回填正确性经 handler 绑定结果验证）。
func newLoginRateTestRouter(mws []gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(mws...)
	r.POST("/tokens", func(c *gin.Context) {
		var in struct {
			Account  string `json:"account"`
			Password string `json:"password"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "bind failed"})
			return
		}
		c.JSON(http.StatusOK, in)
	})
	return r
}

// newLoginRateTestServer 真实 HTTP 服务（429 与响应头断言的可达性口径）。
func newLoginRateTestServer(mws []gin.HandlerFunc) *httptest.Server {
	srv := httptest.NewServer(newLoginRateTestRouter(mws))
	return srv
}

// doLoginRateRequest 真实 HTTP POST /tokens。
func doLoginRateRequest(t *testing.T, srv *httptest.Server, body string) *http.Response {
	t.Helper()

	resp, err := http.Post(srv.URL+"/tokens", "application/json", strings.NewReader(body))
	require.NoError(t, err, "真实 HTTP 请求应成功")
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// avoidMinuteBoundary ulule 内存限流器为绝对固定分钟窗：用例恰跨分钟边界
// （59.9s→0.0s）时计数清零、连续计数断言偶发红（时间边界类 flake，与
// 跨午夜日期翻转同族）。距下一分钟边界 <2s 时 sleep 跨过（+50ms 余量）。
// 依赖「连续请求计同窗」前提的用例开头调用；直通/回填类用例无需。
func avoidMinuteBoundary(t *testing.T) {
	t.Helper()
	now := time.Now()
	remain := time.Minute - now.Sub(now.Truncate(time.Minute))
	if remain < 2*time.Second {
		time.Sleep(remain + 50*time.Millisecond)
	}
}

// TestLoginRateLimitBoundary 两级边界：限额 3/2（IP/账号）便于触发——
// 前 2 次同账号 200、第 3 次 429（account 维度先触：IP 计数 3≤3 尚未触顶，
// 账号计数 3>2 触顶）；429 响应形态即 pkg 形态（验收口径）。
func TestLoginRateLimitBoundary(t *testing.T) {
	avoidMinuteBoundary(t)
	// enabled 缺省（nil=开，安全默认）
	setLoginRateLimitConfig(t, nil, 3, 2)

	srv := newLoginRateTestServer(LoginRateLimit("user"))
	t.Cleanup(srv.Close)

	body := `{"account":"boundary@t.com","password":"pass-123"}`
	for i := 1; i <= 2; i++ {
		resp := doLoginRateRequest(t, srv, body)
		assert.Equal(t, http.StatusOK, resp.StatusCode, "第 %d 次同账号登录应放行", i)
	}

	resp := doLoginRateRequest(t, srv, body)
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode, "第 3 次同账号登录应被账号维度限流")
	// 拒响应来自账号级限流器（限额 2；IP 级限额 3 未触顶）
	assert.Equal(t, "2", resp.Header.Get("X-RateLimit-Limit"), "X-RateLimit-Limit 应为账号级限额 2（account 维度先触）")
	assert.NotEmpty(t, resp.Header.Get("Retry-After"), "超限响应应带 Retry-After 头")
	var payload struct {
		Error      string `json:"error"`
		RetryAfter int64  `json:"retry_after"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&payload), "429 响应应为 pkg JSON 形态")
	assert.Equal(t, "Too many requests", payload.Error)
	assert.GreaterOrEqual(t, payload.RetryAfter, int64(0), "retry_after 应为非负秒数")
}

// TestLoginRateLimitDisabled enabled=false 直通：先以默认开构造（enabled
// 每请求读 global.Config()，热更语义），构造后置 false——连发超限额请求
// 仍全 200（若非每请求读配置，此处会 429）。
func TestLoginRateLimitDisabled(t *testing.T) {
	setLoginRateLimitConfig(t, nil, 3, 2)
	mws := LoginRateLimit("user")

	// 构造后关停：显式 false 才关闭（nil=开）
	disabled := false
	config.Current().Server.User.RateLimit.Enabled = &disabled

	srv := newLoginRateTestServer(mws)
	t.Cleanup(srv.Close)

	body := `{"account":"disabled@t.com","password":"pass-123"}`
	for i := 1; i <= 4; i++ { // 超 3/2 限额仍应直通
		resp := doLoginRateRequest(t, srv, body)
		assert.Equal(t, http.StatusOK, resp.StatusCode, "enabled=false 第 %d 次请求应直通", i)
	}
}

// TestLoginRateLimitBodyRestored 回填正确性（测试钉点）：限流中间件预读
// body 提取账号后，handler 仍能读到完整 JSON body（账号与密码字段均无损）。
func TestLoginRateLimitBodyRestored(t *testing.T) {
	// 默认限额 10/5：不触发拒，聚焦回填正确性
	setLoginRateLimitConfig(t, nil, 10, 5)

	srv := newLoginRateTestServer(LoginRateLimit("user"))
	t.Cleanup(srv.Close)

	resp := doLoginRateRequest(t, srv, `{"account":"restore@t.com","password":"secret-pass"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, "放行请求应到达 handler")

	var echoed struct {
		Account  string `json:"account"`
		Password string `json:"password"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&echoed), "handler 绑定回显应成功")
	assert.Equal(t, "restore@t.com", echoed.Account, "handler 应能读到完整 body（account 字段回填无损）")
	assert.Equal(t, "secret-pass", echoed.Password, "handler 应能读到完整 body（password 字段回填无损）")
}

// TestLoginRateLimitFallbackToIP body 无 account 字段 → 账号级键退化纯
// IP 键（键空间收敛为仅 IP 维度，同 IP 共享计数）：请求仍被限流兜底
// （fail-safe——缺字段不构成限流旁路）。
func TestLoginRateLimitFallbackToIP(t *testing.T) {
	avoidMinuteBoundary(t)
	setLoginRateLimitConfig(t, nil, 3, 2)

	srv := newLoginRateTestServer(LoginRateLimit("user"))
	t.Cleanup(srv.Close)

	body := `{"password":"no-account"}`
	resp := doLoginRateRequest(t, srv, body)
	assert.Equal(t, http.StatusOK, resp.StatusCode, "第 1 次无 account 请求应放行")
	resp = doLoginRateRequest(t, srv, body)
	assert.Equal(t, http.StatusOK, resp.StatusCode, "第 2 次无 account 请求应放行")
	resp = doLoginRateRequest(t, srv, body)
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode,
		"第 3 次无 account 请求应触发限流（回退纯 IP 键后同 IP 共享计数，不构成旁路）")
}

// TestLoginRateLimitDefaultLimits 限额未配置（0）取集中缺省（IP 10/min、账号
// 5/min；取值方法层 <=0 回落缺省，负数由配置解析期校验拦截）——
// 配置三态语义补全（nil=开、false=关分别由 Boundary/Disabled 覆盖）：
// 10 个不同账号连发全放行、第 11 次 IP 维度默认 10 触顶；新实例同账号
// 连发 5 次放行、第 6 次账号维度默认 5 触顶。
func TestLoginRateLimitDefaultLimits(t *testing.T) {
	avoidMinuteBoundary(t)                // 双实例两段连续请求，两段各开头一次（第二段见 srv2 前）
	setLoginRateLimitConfig(t, nil, 0, 0) // 限额 0/0（未配置）→ 集中缺省

	srv := newLoginRateTestServer(LoginRateLimit("user"))
	t.Cleanup(srv.Close)

	// IP 维度默认 10：10 个不同账号（账号维度各自计数）全放行
	for i := 1; i <= 10; i++ {
		resp := doLoginRateRequest(t, srv,
			`{"account":"default-ip-`+strconv.Itoa(i)+`@t.com","password":"pass"}`)
		assert.Equal(t, http.StatusOK, resp.StatusCode, "第 %d 个不同账号请求应放行（IP 默认 10 未触顶）", i)
	}
	resp := doLoginRateRequest(t, srv, `{"account":"default-ip-11@t.com","password":"pass"}`)
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode, "第 11 次请求应被 IP 维度默认限额 10 触顶")
	assert.Equal(t, "10", resp.Header.Get("X-RateLimit-Limit"), "X-RateLimit-Limit 应为 IP 级默认限额 10")

	// 账号维度默认 5：新中间件实例（IP 计数归零），同账号连发。
	// 第二段前再防一次边界：极端慢载下首段（11 个回环请求）可能耗时
	// 跨过分钟边界，开头一次防御覆盖不到第二段的连续计数前提。
	avoidMinuteBoundary(t)
	srv2 := newLoginRateTestServer(LoginRateLimit("user"))
	t.Cleanup(srv2.Close)
	body := `{"account":"default-acct@t.com","password":"pass"}`
	for i := 1; i <= 5; i++ {
		resp := doLoginRateRequest(t, srv2, body)
		assert.Equal(t, http.StatusOK, resp.StatusCode, "第 %d 次同账号请求应放行（账号默认 5 未触顶）", i)
	}
	resp = doLoginRateRequest(t, srv2, body)
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode, "第 6 次同账号请求应被账号维度默认限额 5 触顶")
	assert.Equal(t, "5", resp.Header.Get("X-RateLimit-Limit"), "X-RateLimit-Limit 应为账号级默认限额 5")
}

// TestLoginRateLimitOversizeBody 超长 body（>1MB）不全量缓冲（预认证端点
// 内存加固）：预读在 1MB 上限处报错走既有回退路径——空账号键（同 IP
// 共享计数）+ handler 侧对残缺 body 绑定自然 400，请求不被限流件炸掉。
// 判别点：三个不同账号的超长请求共享回退键，第 3 次被账号级限额 2 触顶
// 429——若无 1MB 上限，完整 JSON 会被解析出各自账号键，三请求均放行
// 到 handler（200 回显）。
func TestLoginRateLimitOversizeBody(t *testing.T) {
	avoidMinuteBoundary(t)
	setLoginRateLimitConfig(t, nil, 3, 2)

	srv := newLoginRateTestServer(LoginRateLimit("user"))
	t.Cleanup(srv.Close)

	// 完整 body 是合法 JSON（account 各不相同）但总长 >1MB：
	// 预读截断后 unmarshal 失败 → 空账号回退键
	newBody := func(account string) string {
		return `{"account":"` + account + `","password":"p","padding":"` +
			strings.Repeat("a", 1<<20) + `"}`
	}

	// 前两次：到达 handler，残缺 body 绑定失败 → 400（非 500/连接异常）
	for i := 1; i <= 2; i++ {
		resp := doLoginRateRequest(t, srv, newBody("oversize-"+strconv.Itoa(i)+"@t.com"))
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode,
			"超长 body 第 %d 次应到达 handler 并对残缺 body 自然 400", i)
	}

	// 第三个不同账号：回退纯 IP 键共享计数已到账号级限额 → 429
	resp := doLoginRateRequest(t, srv, newBody("oversize-3@t.com"))
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode,
		"第 3 个不同账号的超长 body 请求应被回退纯 IP 键限流（1MB 上限使超长 body 不参与账号维度）")
	assert.Equal(t, "2", resp.Header.Get("X-RateLimit-Limit"), "拒响应来自账号级回退键（限额 2）")
}

// --- Redis 全局精确计数（多实例共享）分节 ---

// TestLoginRateLimitSharedAcrossInstances Redis store 共享计数：两组限流件
// （模拟两实例）共享同一 Redis 客户端——IP 维度合计计数，两实例合计第 11
// 次即 429（2×10 ≠ 20，多实例各自计数的缺口核心断言）。账号维度逐请求
// 各异（不触发 5/min 账号级），仅观察 IP 级共享。
func TestLoginRateLimitSharedAcrossInstances(t *testing.T) {
	avoidMinuteBoundary(t)
	setLoginRateLimitConfig(t, nil, 10, 5)

	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	srvA := newLoginRateTestServer(loginLimiters("user", client))
	t.Cleanup(srvA.Close)
	srvB := newLoginRateTestServer(loginLimiters("user", client))
	t.Cleanup(srvB.Close)

	for i := 0; i < 10; i++ {
		resp := doLoginRateRequest(t, srvA, fmt.Sprintf(`{"account":"a%d","password":"x"}`, i))
		require.Equal(t, http.StatusOK, resp.StatusCode, "实例 A 第 %d 次应放行", i+1)
	}

	resp := doLoginRateRequest(t, srvB, `{"account":"aB","password":"x"}`)
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode,
		"两实例合计第 11 次应 429（Redis 共享计数）")
}

// TestLoginRateLimitRedisPortIsolation 端口前缀隔离：user 与 admin 共享同一
// Redis 客户端，各自 10 次同 IP 请求均放行（前缀分端口，互不掺水）。
func TestLoginRateLimitRedisPortIsolation(t *testing.T) {
	avoidMinuteBoundary(t)
	setLoginRateLimitConfig(t, nil, 10, 5)

	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	srvUser := newLoginRateTestServer(loginLimiters("user", client))
	t.Cleanup(srvUser.Close)
	srvAdmin := newLoginRateTestServer(loginLimiters("admin", client))
	t.Cleanup(srvAdmin.Close)

	for i := 0; i < 10; i++ {
		resp := doLoginRateRequest(t, srvUser, fmt.Sprintf(`{"account":"u%d","password":"x"}`, i))
		require.Equal(t, http.StatusOK, resp.StatusCode, "user 端口第 %d 次应放行", i+1)
	}
	for i := 0; i < 10; i++ {
		resp := doLoginRateRequest(t, srvAdmin, fmt.Sprintf(`{"account":"m%d","password":"x"}`, i))
		require.Equal(t, http.StatusOK, resp.StatusCode, "admin 端口共享 Redis 下第 %d 次仍应放行（前缀隔离）", i+1)
	}
}

// TestIPOnlyRateLimit 仅 IP 级一级限流（无账号语义公开端点）：达到
// ip_per_minute 即 429；无 account 字段的 body 不触发账号级拦截——IP 限额
// (3) 故意大于账号限额 (2)：若误挂账号级限流，无账号 body 走纯 IP 回退键
// 第 3 次即以限额 2 触顶；仅 IP 级时应第 4 次才以限额 3 触顶。
func TestIPOnlyRateLimit(t *testing.T) {
	avoidMinuteBoundary(t)
	setLoginRateLimitConfig(t, nil, 3, 2)

	srv := newLoginRateTestServer([]gin.HandlerFunc{IPOnlyRateLimit("user")})
	t.Cleanup(srv.Close)

	body := `{"password":"no-account"}`
	for i := 1; i <= 3; i++ {
		resp := doLoginRateRequest(t, srv, body)
		assert.Equal(t, http.StatusOK, resp.StatusCode, "第 %d 次无账号请求应放行（仅 IP 级，无账号维度）", i)
	}
	resp := doLoginRateRequest(t, srv, body)
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode, "第 4 次应被 IP 级限额 3 触顶")
	assert.Equal(t, "3", resp.Header.Get("X-RateLimit-Limit"), "拒响应应来自 IP 级限流器（限额 3）")
	assert.NotEmpty(t, resp.Header.Get("Retry-After"), "超限响应应带 Retry-After 头")
}

// TestIPOnlyRateLimitDisabled enabled=false 直通：先以默认开构造（enabled
// 每请求读 global.Config()，热更语义），构造后置 false——超限额连发仍全 200。
func TestIPOnlyRateLimitDisabled(t *testing.T) {
	setLoginRateLimitConfig(t, nil, 3, 2)
	mw := IPOnlyRateLimit("user")

	// 构造后关停：显式 false 才关闭（nil=开）
	disabled := false
	config.Current().Server.User.RateLimit.Enabled = &disabled

	srv := newLoginRateTestServer([]gin.HandlerFunc{mw})
	t.Cleanup(srv.Close)

	body := `{"password":"no-account"}`
	for i := 1; i <= 4; i++ { // 超 IP 限额 3 仍应直通
		resp := doLoginRateRequest(t, srv, body)
		assert.Equal(t, http.StatusOK, resp.StatusCode, "enabled=false 第 %d 次请求应直通", i)
	}
}

// TestLoginRateLimitStoreErrFailOpen Redis 运行期故障：放行不 500
// （WithRateLimitFailOpen 生效——限流是软保护，不连坐登录可用性）。
func TestLoginRateLimitStoreErrFailOpen(t *testing.T) {
	setLoginRateLimitConfig(t, nil, 10, 5)

	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	srv := newLoginRateTestServer(loginLimiters("user", client))
	t.Cleanup(srv.Close)

	resp := doLoginRateRequest(t, srv, `{"account":"a1","password":"x"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	mr.Close()

	resp2 := doLoginRateRequest(t, srv, `{"account":"a2","password":"x"}`)
	assert.Equal(t, http.StatusOK, resp2.StatusCode, "Redis 故障期应放行（fail-open）而非 500")
}
