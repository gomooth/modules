package config

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestOrDefaultMethodsReturnDefaultsWhenZero 零值配置上各取值方法回落到缺省
// 常量：数值键未配置（零值）或负值同走缺省，正值透传（另见
// TestOrDefaultMethodsReturnConfiguredValues）。
func TestOrDefaultMethodsReturnDefaultsWhenZero(t *testing.T) {
	c := &ProjectConfig{}

	assert.Equal(t, DefaultMaxBodyBytes, c.MaxBodyBytesOrDefault())
	assert.Equal(t, DefaultAccessTokenTTLSeconds*time.Second, c.AccessTokenTTLOrDefault())
	assert.Equal(t, DefaultUserSessionRedisDB, c.UserSessionRedisDB())
	assert.Equal(t, DefaultAdminSessionRedisDB, c.AdminSessionRedisDB())
	assert.Equal(t, DefaultIdempotencyWindowSeconds*time.Second, c.IdempotencyWindowOrDefault())

	assert.Equal(t, DefaultLoginRateIPPerMinute, c.Server.User.RateLimit.IPPerMinuteOrDefault())
	assert.Equal(t, DefaultLoginRateAccountPerMinute, c.Server.User.RateLimit.AccountPerMinuteOrDefault())
	assert.Equal(t, DefaultLoginRateIPPerMinute, c.Server.Admin.RateLimit.IPPerMinuteOrDefault())
	assert.Equal(t, DefaultLoginRateAccountPerMinute, c.Server.Admin.RateLimit.AccountPerMinuteOrDefault())

	assert.Equal(t, DefaultHTTPCacheTTLSeconds*time.Second, c.Server.User.Cache.DefaultTTLOrDefault())
	assert.Equal(t, DefaultHTTPCacheTTLSeconds*time.Second, c.Server.Admin.Cache.DefaultTTLOrDefault())
	assert.Equal(t, DefaultHTTPCacheTTLSeconds*time.Second, c.Server.OpenAPI.Cache.DefaultTTLOrDefault())

	// 规则级 ttl 未写（<=0）回落段级传入值
	assert.Equal(t, 5*time.Second, HTTPCacheRule{}.TTLOrDefault(5*time.Second))

	// 负值与零值同口径（<=0 取缺省；会话 DB 例外——仅 0 视为未配置，见
	// TestOrDefaultMethodsReturnConfiguredValues）
	c.Server.MaxBodyBytes = -1
	assert.Equal(t, DefaultMaxBodyBytes, c.MaxBodyBytesOrDefault())
	c.App.AccessTokenTTL = -1
	assert.Equal(t, DefaultAccessTokenTTLSeconds*time.Second, c.AccessTokenTTLOrDefault())
	c.Server.OpenAPI.Idempotency.WindowSeconds = -1
	assert.Equal(t, DefaultIdempotencyWindowSeconds*time.Second, c.IdempotencyWindowOrDefault())
	c.Server.User.RateLimit.IPPerMinute = -1
	assert.Equal(t, DefaultLoginRateIPPerMinute, c.Server.User.RateLimit.IPPerMinuteOrDefault())
	c.Server.Admin.RateLimit.AccountPerMinute = -1
	assert.Equal(t, DefaultLoginRateAccountPerMinute, c.Server.Admin.RateLimit.AccountPerMinuteOrDefault())
	c.Server.User.Cache.DefaultTTL = -1
	assert.Equal(t, DefaultHTTPCacheTTLSeconds*time.Second, c.Server.User.Cache.DefaultTTLOrDefault())
	assert.Equal(t, 5*time.Second, HTTPCacheRule{TTL: -1}.TTLOrDefault(5*time.Second))
}

// TestOrDefaultMethodsReturnConfiguredValues 配置了正值的键原值透传：取值方法
// 只补缺省、不改写显式配置。
func TestOrDefaultMethodsReturnConfiguredValues(t *testing.T) {
	c := &ProjectConfig{}
	c.Server.MaxBodyBytes = 2048
	c.Server.ShutdownTimeoutSeconds = 45
	c.App.AccessTokenTTL = 60
	c.Server.User.Session.DB = 3
	c.Server.Admin.Session.DB = 4
	c.Server.OpenAPI.Idempotency.WindowSeconds = 120
	c.Server.User.RateLimit.IPPerMinute = 25
	c.Server.User.RateLimit.AccountPerMinute = 7
	c.Server.Admin.RateLimit.IPPerMinute = 26
	c.Server.Admin.RateLimit.AccountPerMinute = 8
	c.Server.User.Cache.DefaultTTL = 90
	c.Server.Admin.Cache.DefaultTTL = 91
	c.Server.OpenAPI.Cache.DefaultTTL = 92

	assert.Equal(t, int64(2048), c.MaxBodyBytesOrDefault())
	assert.Equal(t, 45*time.Second, c.ShutdownTimeout())
	assert.Equal(t, 60*time.Second, c.AccessTokenTTLOrDefault())
	assert.Equal(t, 3, c.UserSessionRedisDB())
	assert.Equal(t, 4, c.AdminSessionRedisDB())
	assert.Equal(t, 120*time.Second, c.IdempotencyWindowOrDefault())
	assert.Equal(t, int64(25), c.Server.User.RateLimit.IPPerMinuteOrDefault())
	assert.Equal(t, int64(7), c.Server.User.RateLimit.AccountPerMinuteOrDefault())
	assert.Equal(t, int64(26), c.Server.Admin.RateLimit.IPPerMinuteOrDefault())
	assert.Equal(t, int64(8), c.Server.Admin.RateLimit.AccountPerMinuteOrDefault())
	assert.Equal(t, 90*time.Second, c.Server.User.Cache.DefaultTTLOrDefault())
	assert.Equal(t, 91*time.Second, c.Server.Admin.Cache.DefaultTTLOrDefault())
	assert.Equal(t, 92*time.Second, c.Server.OpenAPI.Cache.DefaultTTLOrDefault())
	assert.Equal(t, 60*time.Second, HTTPCacheRule{TTL: 60}.TTLOrDefault(5*time.Second))

	// 会话 DB 仅 0 视为未配置：其余值（含负值）原样透传，缺省补齐不越权改写
	c.Server.User.Session.DB = -2
	assert.Equal(t, -2, c.UserSessionRedisDB(), "会话 DB 仅 0 视为未配置，其余原样透传")
}

// TestJobTimeoutOrDefault 定时任务单轮超时（[job].timeout）取值三态：
// 未配置（nil）取缺省；显式 0 = 关闭、原样返回；正值按秒转 Duration。
func TestJobTimeoutOrDefault(t *testing.T) {
	var j jobConfig
	assert.Equal(t, DefaultJobTimeout, j.TimeoutOrDefault())

	off := int64(0)
	j.Timeout = &off
	assert.Equal(t, time.Duration(0), j.TimeoutOrDefault(), "显式 0 = 关闭超时，原样返回")

	secs := int64(30)
	j.Timeout = &secs
	assert.Equal(t, 30*time.Second, j.TimeoutOrDefault())
}

// TestConfigPollIntervalOrDefault 远程配置轮询间隔（[app].config_poll_interval）
// 取值三态：未配置（nil）取缺省；显式 0 = 关闭、原样返回；正值按秒转 Duration。
func TestConfigPollIntervalOrDefault(t *testing.T) {
	var c ProjectConfig
	assert.Equal(t, DefaultConfigPollIntervalSeconds*time.Second, c.ConfigPollIntervalOrDefault())

	off := 0
	c.App.ConfigPollInterval = &off
	assert.Equal(t, time.Duration(0), c.ConfigPollIntervalOrDefault(), "显式 0 = 关闭轮询，原样返回")

	secs := 30
	c.App.ConfigPollInterval = &secs
	assert.Equal(t, 30*time.Second, c.ConfigPollIntervalOrDefault())
}

// TestExampleDefaultNumbersMatchConstants 出厂 example 的数值键与缺省常量
// 对齐：example 里写着的数字就是缺省值的文档形态，任一侧漂移即报警。
// 开放面缓存 default_ttl（900）为示例值、非缺省，不入表。
func TestExampleDefaultNumbersMatchConstants(t *testing.T) {
	// go test 的 CWD 是包目录，example 相对包目录两级向上
	raw, err := os.ReadFile("../../storage/config/config.example.toml")
	require.NoError(t, err, "example 配置文件应随仓存在")

	cfg, _, err := ParseConfig(raw)
	require.NoError(t, err, "出厂 example 应可解析")

	cases := []struct {
		key  string
		got  any
		want any
	}{
		{"server.max_body_bytes", cfg.MaxBodyBytesOrDefault(), DefaultMaxBodyBytes},
		{"server.openapi.idempotency.window_seconds", cfg.IdempotencyWindowOrDefault(), DefaultIdempotencyWindowSeconds * time.Second},
		{"app.access_token_ttl", cfg.AccessTokenTTLOrDefault(), DefaultAccessTokenTTLSeconds * time.Second},
		{"server.user.rate_limit.ip_per_minute", cfg.Server.User.RateLimit.IPPerMinuteOrDefault(), DefaultLoginRateIPPerMinute},
		{"server.user.rate_limit.account_per_minute", cfg.Server.User.RateLimit.AccountPerMinuteOrDefault(), DefaultLoginRateAccountPerMinute},
		{"server.admin.rate_limit.ip_per_minute", cfg.Server.Admin.RateLimit.IPPerMinuteOrDefault(), DefaultLoginRateIPPerMinute},
		{"server.admin.rate_limit.account_per_minute", cfg.Server.Admin.RateLimit.AccountPerMinuteOrDefault(), DefaultLoginRateAccountPerMinute},
		{"server.user.session.db", cfg.UserSessionRedisDB(), DefaultUserSessionRedisDB},
		{"server.admin.session.db", cfg.AdminSessionRedisDB(), DefaultAdminSessionRedisDB},
		{"server.user.cache.default_ttl", cfg.Server.User.Cache.DefaultTTLOrDefault(), DefaultHTTPCacheTTLSeconds * time.Second},
		{"server.admin.cache.default_ttl", cfg.Server.Admin.Cache.DefaultTTLOrDefault(), DefaultHTTPCacheTTLSeconds * time.Second},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, tc.got, "example 键 %s 应与缺省常量一致", tc.key)
	}
}

// TestDocsDefaultNumbersMatchConstants 文档（docs/configuration.md）写着的缺省
// 数字与缺省常量对拍：含键名的行须整字匹配到常量十进制文本——数字两侧不得
// 紧邻其他数字（防「10」被「100」顶替满足，整组缺省数字 ×10 的漂移漏报），
// 任一侧漂移即报警（与 TestExampleDefaultNumbersMatchConstants 同口径，守护面
// 是文档而非 example）。
func TestDocsDefaultNumbersMatchConstants(t *testing.T) {
	// go test 的 CWD 是包目录，docs 相对包目录两级向上
	raw, err := os.ReadFile("../../docs/configuration.md")
	require.NoError(t, err, "配置文档应随仓存在")

	// 键名子串 → 缺省常量十进制文本（与 defaults.go 常量一一对拍）
	cases := []struct {
		key     string
		wantNum string
	}{
		{"max_body_bytes", "10485760"},
		{"shutdown_timeout", "10"},
		{"access_token_ttl", "1800"},
		{"ip_per_minute", "10"},
		{"account_per_minute", "5"},
		{"default_ttl", "300"},
		{"window_seconds", "86400"},
	}

	lines := strings.Split(string(raw), "\n")
	for _, tc := range cases {
		// 词边界整字匹配：(^|非数字) 数字 (非数字|$)
		numRe := regexp.MustCompile(`(^|[^0-9])` + regexp.QuoteMeta(tc.wantNum) + `([^0-9]|$)`)
		found := false
		for _, line := range lines {
			if strings.Contains(line, tc.key) && numRe.MatchString(line) {
				found = true
				break
			}
		}
		assert.True(t, found,
			"文档应存在同时含键名 %q 与缺省数字 %s 的行（数字整字匹配，缺省数字与 internal/config/defaults.go 常量对拍）",
			tc.key, tc.wantNum)
	}
}
