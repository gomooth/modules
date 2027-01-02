package middleware

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/filter"
	"server-api/modules/audit/internal/model"
	sharedaudit "server-api/shared/audit"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// setAuditEnabled 显式钉 enabled（防真实配置文件的开关干扰用例），字段级保存/恢复防泄漏。
// 默认关语义（用户裁定 2026-11-28）下采集用例须显式传 true——普通 bool 零值即关。
func setAuditEnabled(t *testing.T, enabled bool) {
	t.Helper()
	saved := config.Current().Server.Admin.Audit.Enabled
	t.Cleanup(func() { config.Current().Server.Admin.Audit.Enabled = saved })
	config.Current().Server.Admin.Audit.Enabled = enabled
}

// fakeSink 收集 model.AuditLog 的测试 sink（middleware 注入点）。
type fakeSink struct {
	mu  sync.Mutex
	got []model.AuditLog
}

func (f *fakeSink) sink(e model.AuditLog) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, e)
}

func (f *fakeSink) entries() []model.AuditLog {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]model.AuditLog(nil), f.got...)
}

// TestSanitizeParams 脱敏纯函数表驱动（键名掩码/PII/截断/原样）。
func TestSanitizeParams(t *testing.T) {
	cases := []struct {
		name     string
		rawQuery string
		body     string
		want     string
	}{
		{"query 无敏感字段原样", "page=2&keyword=hello", "", "page=2&keyword=hello"},
		{"query 敏感键掩码（大小写不敏感）", "Password=abc&token=tok1&user=bob", "",
			"Password=****&token=****&user=bob"},
		{"query 值内手机号掩码", "tel=13812345678", "", "tel=138****5678"},
		{"query flag 段原样", "flag&x=1", "", "flag&x=1"},
		{"JSON 敏感键掩码", "", `{"account":"bob","password":"secret"}`,
			`{"account":"bob","password":"****"}`},
		{"JSON 键大小写不敏感", "", `{"TOKEN":"t","Key":"k","note":"n"}`,
			`{"Key":"****","TOKEN":"****","note":"n"}`},
		{"JSON 字符串值手机号", "", `{"phone":"13812345678"}`, `{"phone":"138****5678"}`},
		{"JSON 身份证（含尾位 X）", "", `{"id":"11010119900101123X","id2":"110101199001011234"}`,
			`{"id":"1101**********123X","id2":"1101**********1234"}`},
		{"JSON 嵌套敏感键与 PII", "",
			`{"user":{"secret":"s","mobile":"13812345678"},"list":[{"token":"t"},{"x":1}]}`,
			`{"list":[{"token":"****"},{"x":1}],"user":{"mobile":"138****5678","secret":"****"}}`},
		{"非 JSON body 整串 PII 掩码", "", `phone=13812345678`, "phone=138****5678"},
		{"form-urlencoded 形态（middleware 侧路由至 query 同款键名脱敏）",
			"account=bob&password=x&tel=13812345678", "",
			"account=bob&password=****&tel=138****5678"},
		{"超长 query 截 512 字节", "k=" + strings.Repeat("x", 600), "",
			"k=" + strings.Repeat("x", 510)},
		{"截断回退合法 UTF-8 边界", "k=z" + strings.Repeat("中", 200), "",
			"k=z" + strings.Repeat("中", 169)},
		{"空输入", "", "", ""},
		{"query+body 同给钉行为（生产按方法二选一）", "a=1", `{"b":2}`, `a=1&{"b":2}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body []byte
			if tc.body != "" {
				body = []byte(tc.body)
			}
			assert.Equal(t, tc.want, sanitizeParams(tc.rawQuery, body))
			assert.LessOrEqual(t, len(sanitizeParams(tc.rawQuery, body)), 512, "快照不得超 512 字节")
		})
	}
}

// TestSanitizeParamsSensitiveKeyVariants 敏感键归一化包含匹配（历史教训：
// 精确等于匹配漏掉驼峰 oldPassword/newPassword（改密端点真实键）与
// access_token——改密成功即把旧+新口令明文落 audit_logs.BodyDigest）。
// JSON/query/form 三路径同表驱动；键集抄自 modules/account/internal/service
// 下各 request.go 的 json 标签（oldPassword/newPassword/account/nickname/
// avatarUrl/genres 等，驼峰真实形态）。
func TestSanitizeParamsSensitiveKeyVariants(t *testing.T) {
	cases := []struct {
		name     string
		rawQuery string
		body     string
		want     string
	}{
		{"JSON 路径：改密请求三值全掩", "",
			`{"oldPassword":"x","newPassword":"y","access_token":"t"}`,
			`{"access_token":"****","newPassword":"****","oldPassword":"****"}`},
		{"query 路径：改密请求三值全掩",
			"oldPassword=x&newPassword=y&access_token=t", "",
			"oldPassword=****&newPassword=****&access_token=****"},
		{"form 路径（middleware 路由至 query 同款）：改密请求三值全掩",
			"oldPassword=x&newPassword=y&access_token=t", "",
			"oldPassword=****&newPassword=****&access_token=****"},
		{"snake/kebab/驼峰形态折叠", "",
			`{"api-token":"t","client_secret":"s","userPasswd":"p"}`,
			`{"api-token":"****","client_secret":"****","userPasswd":"****"}`},
		{"嵌套与数组深度的变体键", "",
			`{"data":{"oldPassword":"x"},"items":[{"newPassword":"y"}]}`,
			`{"data":{"oldPassword":"****"},"items":[{"newPassword":"****"}]}`},
		{"JSON 路径：api_key/apiKey 归一化命中（apikey 补齐）", "",
			`{"api_key":"k1","apiKey":"k2"}`,
			`{"apiKey":"****","api_key":"****"}`},
		{"apikey 词表无误伤（monkey/keyboard 原样）", "",
			`{"monkey":"m","keyboard":"kb"}`,
			`{"keyboard":"kb","monkey":"m"}`},
		{"Authorization 变体", "Authorization=Bearer+xx", "",
			"Authorization=****"},
		{"非敏感真实键不误掩", "",
			`{"account":"bob","nickname":"n","avatarUrl":"u","genres":[1,2]}`,
			`{"account":"bob","avatarUrl":"u","genres":[1,2],"nickname":"n"}`},
		{"key 仅精确匹配（keyword 等常规键不误伤）", "keyword=hello&key=k", "",
			"keyword=hello&key=****"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body []byte
			if tc.body != "" {
				body = []byte(tc.body)
			}
			assert.Equal(t, tc.want, sanitizeParams(tc.rawQuery, body))
		})
	}
}

// TestAuditMiddlewareChangePasswordMasked 改密端点形态回归（历史教训：
// PUT /admin/auth/passwords 的 oldPassword/newPassword 驼峰键此前不命中精确
// 清单 → 旧+新口令明文落库）。JSON/form/query 三提交形态全掩。
func TestAuditMiddlewareChangePasswordMasked(t *testing.T) {
	setAuditEnabled(t, true)

	fake := &fakeSink{}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Middleware("admin", fake.sink))
	r.PUT("/admin/auth/passwords", func(c *gin.Context) { c.Status(http.StatusOK) })

	// JSON 形态（真实端点提交形态）
	req := httptest.NewRequest(http.MethodPut, "/admin/auth/passwords",
		strings.NewReader(`{"oldPassword":"old-secret","newPassword":"new-secret"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(httptest.NewRecorder(), req)

	// form 形态（同端点 form 提交）
	req2 := httptest.NewRequest(http.MethodPut, "/admin/auth/passwords",
		strings.NewReader("oldPassword=old-secret&newPassword=new-secret"))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(httptest.NewRecorder(), req2)

	// query 形态（GET 类端点同键集）
	req3 := httptest.NewRequest(http.MethodGet, "/admin/auth/passwords?oldPassword=x&newPassword=y", nil)
	r.ServeHTTP(httptest.NewRecorder(), req3)

	entries := fake.entries()
	require.Len(t, entries, 3)
	for i, e := range entries {
		assert.NotContains(t, e.BodyDigest, "secret", "形态 %d：口令不得明文落审计", i)
		assert.NotContains(t, e.BodyDigest, "=x", "形态 %d：口令不得明文落审计", i)
		assert.NotContains(t, e.BodyDigest, "=y", "形态 %d：口令不得明文落审计", i)
	}
	assert.Equal(t, `{"newPassword":"****","oldPassword":"****"}`, entries[0].BodyDigest)
	assert.Equal(t, "oldPassword=****&newPassword=****", entries[1].BodyDigest)
	assert.Equal(t, "oldPassword=****&newPassword=****", entries[2].BodyDigest)
}

// TestDigestOfBodyShapeRouting digestOf 的 body 形态路由与 CT 声明解耦
// （JSON body 配 form-urlencoded 头 → 走 k=v 路径 →
// 串内无 `=`、Cut 失败退化整串 PII 掩码 → 口令明文）。
func TestDigestOfBodyShapeRouting(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name     string
		method   string
		ct       string
		rawQuery string
		body     string
		want     string
	}{
		{"JSON body + form CT（畸形 CT 绕过回归）", http.MethodPost,
			"application/x-www-form-urlencoded", "",
			`{"oldPassword":"x","newPassword":"y"}`,
			`{"newPassword":"****","oldPassword":"****"}`},
		{"JSON body + 无 CT", http.MethodPost, "", "",
			`{"password":"x"}`, `{"password":"****"}`},
		{"JSON body + JSON CT（原路径不回归）", http.MethodPost, "application/json", "",
			`{"password":"x"}`, `{"password":"****"}`},
		{"JSON body + query（query 段并入快照）", http.MethodPost, "application/json",
			"oldPassword=q",
			`{"password":"x"}`, "oldPassword=****&{\"password\":\"****\"}"},
		{"JSON 数组 body + form CT", http.MethodPost,
			"application/x-www-form-urlencoded", "",
			`[{"password":"x"}]`, `[{"password":"****"}]`},
		{"k=v body + 无 CT（CT 缺失同样走键掩）", http.MethodPost, "", "",
			"oldPassword=x&password=y", "oldPassword=****&password=****"},
		{"k=v body + form CT（原 form 路径不回归）", http.MethodPost,
			"application/x-www-form-urlencoded", "",
			"account=bob&password=x", "account=bob&password=****"},
		{"k=v body + query（query 段并入快照）", http.MethodPost,
			"application/x-www-form-urlencoded", "oldPassword=q",
			"account=bob&password=x", "oldPassword=****&account=bob&password=****"},
		{"GET 走 query 键掩", http.MethodGet, "", "oldPassword=x", "",
			"oldPassword=****"},
		{"body nil（multipart/大 body 跳过预读）退回 query", http.MethodPost,
			"multipart/form-data", "oldPassword=x", "",
			"oldPassword=****"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(tc.method, "/x", strings.NewReader(tc.body))
			if tc.ct != "" {
				c.Request.Header.Set("Content-Type", tc.ct)
			}
			var body []byte
			if tc.body != "" {
				body = []byte(tc.body)
			}
			assert.Equal(t, tc.want, digestOf(c, tc.rawQuery, body))
		})
	}
}

// TestAuditMiddlewareOversizedBodyNotTruncated 大请求体护栏（回归教训：
// 预读 MaxBytesReader 截断 handler——/admin/files/by-base64 回归，base64
// 膨胀 4/3、>~768KB 上传绑定必 400）。真实 HTTP 判别：Content-Length 已知
// 且超 1MB 上限、或未知（chunked）→ 跳过预读，原始 body 原样到达 handler、
// 绑定完整；快照退回 query。
func TestAuditMiddlewareOversizedBodyNotTruncated(t *testing.T) {
	setAuditEnabled(t, true)

	fake := &fakeSink{}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Middleware("admin", fake.sink))
	r.POST("/audit-mw-big", func(c *gin.Context) {
		var in struct {
			Pad      string `json:"pad"`
			Password string `json:"password"`
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"err": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"len": len(in.Pad)})
	})

	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	big := `{"pad":"` + strings.Repeat("x", 2<<20) + `","password":"secret"}`
	t.Run("Content-Length 已知且超 1MB 上限", func(t *testing.T) {
		resp, err := http.Post(srv.URL+"/audit-mw-big", "application/json", strings.NewReader(big))
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		respBody, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode,
			"大 body 不得被预读截断（绑定失败=截断）：%s", respBody)
		assert.Contains(t, string(respBody), `"len":2097152`, "handler 必须收到完整 2MB body")
	})
	t.Run("Content-Length 未知（chunked）", func(t *testing.T) {
		// 匿名结构体包裹 io.Reader：隐藏具体类型，客户端无法预置
		// Content-Length → 强制 chunked 传输（服务端 ContentLength=-1）
		resp, err := http.Post(srv.URL+"/audit-mw-big", "application/json",
			struct{ io.Reader }{strings.NewReader(big)})
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		respBody, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode,
			"未知长度 body 不得被预读截断：%s", respBody)
		assert.Contains(t, string(respBody), `"len":2097152`)
	})

	// 两请求均已入审计；快照退回 query（rawQuery 空 → BodyDigest 空），
	// 不因跳过预读丢行
	entries := fake.entries()
	require.Len(t, entries, 2)
	for _, e := range entries {
		assert.Equal(t, "/audit-mw-big", e.Route)
		assert.Equal(t, http.StatusOK, e.Status)
		assert.Empty(t, e.BodyDigest, "跳过预读的快照应退回 query（此处为空），不得是截断残片")
	}
}

// TestAuditIdentityKey Identity 存取小助手：guard 侧 c.Set 写入 → IdentityFrom 读回。
func TestAuditIdentityKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	_, ok := IdentityFrom(c)
	assert.False(t, ok, "未注入应返回 false")

	c.Set(sharedaudit.IdentityKey, sharedaudit.Identity{UserID: 42, Account: "bob@t.com", Role: "super"})
	id, ok := IdentityFrom(c)
	require.True(t, ok)
	assert.Equal(t, sharedaudit.Identity{UserID: 42, Account: "bob@t.com", Role: "super"}, id)

	// 非 Identity 类型写入（键被误用）→ 视为未注入，不 panic
	c.Set(sharedaudit.IdentityKey, "bogus")
	_, ok = IdentityFrom(c)
	assert.False(t, ok)
}

// TestAuditMiddlewareRecords 中间件全字段采集：POST 预读 body 快照（敏感键掩码）
// + 回填不破坏 handler 绑定 + GET 走 query 快照 + 登录端点形态的 account 回退。
func TestAuditMiddlewareRecords(t *testing.T) {
	setAuditEnabled(t, true)

	fake := &fakeSink{}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Middleware("admin", fake.sink))
	r.POST("/audit-mw-test", func(c *gin.Context) {
		var in struct {
			Account  string `json:"account"`
			Password string `json:"password"`
		}
		if err := c.ShouldBindJSON(&in); err != nil { // 预读+回填后绑定仍可用
			c.JSON(http.StatusBadRequest, gin.H{"err": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"account": in.Account})
	})
	r.GET("/audit-mw-query", func(c *gin.Context) { c.JSON(http.StatusOK, nil) })

	req := httptest.NewRequest(http.MethodPost, "/audit-mw-test",
		strings.NewReader(`{"account":"audit@t.com","password":"secret"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "audit-ua/1.0")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, "预读回填不得破坏 handler 绑定")

	entries := fake.entries()
	require.Len(t, entries, 1)
	e := entries[0]
	assert.Equal(t, "admin", e.Port)
	assert.Equal(t, http.MethodPost, e.Method)
	assert.Equal(t, "/audit-mw-test", e.Route)
	assert.Equal(t, http.StatusOK, e.Status)
	assert.GreaterOrEqual(t, e.LatencyMs, int64(0))
	assert.NotEmpty(t, e.IP)
	assert.Equal(t, "audit-ua/1.0", e.UA)
	assert.Equal(t, `{"account":"audit@t.com","password":"****"}`, e.BodyDigest)
	// guard 未挂：identity 空 → Account 回退 body 的 account 原值（该字段不脱敏）
	assert.Equal(t, uint(0), e.UserID)
	assert.Equal(t, "audit@t.com", e.Account)
	assert.Equal(t, "", e.Role)
	// trace 关：零值 TraceID 的字符串形态（32 个 0，可接受——trace 未启用时的缺省渲染契约）
	assert.Equal(t, "00000000000000000000000000000000", e.TraceID)

	// GET：query 快照（敏感键掩码）
	req2 := httptest.NewRequest(http.MethodGet, "/audit-mw-query?page=2&password=abc", nil)
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	require.Equal(t, http.StatusOK, w2.Code)

	entries = fake.entries()
	require.Len(t, entries, 2)
	assert.Equal(t, "page=2&password=****", entries[1].BodyDigest)
	assert.Equal(t, http.MethodGet, entries[1].Method)
}

// TestAuditMiddlewareIdentity guard 注入 identity（audit 之后挂载的组中间件）→
// 后置采集读到 UserID/Account/Role。
func TestAuditMiddlewareIdentity(t *testing.T) {
	setAuditEnabled(t, true)

	fake := &fakeSink{}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Middleware("admin", fake.sink))
	g := r.Group("/guard-sim", func(c *gin.Context) {
		c.Set(sharedaudit.IdentityKey, sharedaudit.Identity{UserID: 42, Account: "guard@t.com", Role: "super"})
		c.Next()
	})
	g.POST("/x", func(c *gin.Context) { c.Status(http.StatusCreated) })

	req := httptest.NewRequest(http.MethodPost, "/guard-sim/x", strings.NewReader(`{"k":"v"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(httptest.NewRecorder(), req)

	entries := fake.entries()
	require.Len(t, entries, 1)
	assert.Equal(t, uint(42), entries[0].UserID)
	assert.Equal(t, "guard@t.com", entries[0].Account)
	assert.Equal(t, "super", entries[0].Role)
	assert.Equal(t, http.StatusCreated, entries[0].Status)
}

// TestAuditMiddlewareSkipsFreeRoutes 免记清单短路（探针/静态资源不入审计）。
func TestAuditMiddlewareSkipsFreeRoutes(t *testing.T) {
	setAuditEnabled(t, true)

	fake := &fakeSink{}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Middleware("admin", fake.sink))
	for _, path := range []string{"/ping", "/healthz", "/readyz", "/endpoint"} {
		r.GET(path, func(c *gin.Context) { c.Status(http.StatusOK) })
	}
	r.Static("/storage", t.TempDir())                                            // 静态资源前缀免记
	r.GET("/admin/audit/ping", func(c *gin.Context) { c.Status(http.StatusOK) }) // 模块存活探针（免记：监控轮询打点即审计噪音）
	r.GET("/audit-mw-normal", func(c *gin.Context) { c.Status(http.StatusOK) })

	for _, path := range []string{"/ping", "/healthz", "/readyz", "/endpoint", "/storage/a.png", "/admin/audit/ping"} {
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/audit-mw-normal", nil))

	entries := fake.entries()
	require.Len(t, entries, 1, "仅非免记路由入审计")
	assert.Equal(t, "/audit-mw-normal", entries[0].Route)
}

// TestAuditMiddlewareFormBody form-urlencoded body 的键名脱敏（非 JSON
// 退化整串 PII 掩码不做键名掩码，form 打公开登录端点
// 会把口令明文落 BodyDigest）。form body 本身即 k=v 形态 → 走 query 同款
// 路径：敏感键值掩 ****、值 PII 掩码叠加。
func TestAuditMiddlewareFormBody(t *testing.T) {
	setAuditEnabled(t, true)

	fake := &fakeSink{}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Middleware("admin", fake.sink))
	r.POST("/audit-mw-form", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodPost, "/audit-mw-form",
		strings.NewReader("account=bob&password=x&tel=13812345678"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ServeHTTP(httptest.NewRecorder(), req)

	entries := fake.entries()
	require.Len(t, entries, 1)
	assert.Equal(t, "account=bob&password=****&tel=138****5678", entries[0].BodyDigest,
		"form body 必须走键名脱敏（口令不得明文落 audit_logs）")
}

// TestAuditEnabledGate 每请求门控读数语义（用户裁定 2026-11-28：默认关、
// 显式开）：零值/显式 false=关、显式 true=开——钉住缺省关语义（若回退成
// nil=开形态本用例红）。
func TestAuditEnabledGate(t *testing.T) {
	// 全新零值 ProjectConfig（等价 TOML 未配置 audit 段）缺省即关
	assert.False(t, (&config.ProjectConfig{}).Server.Admin.Audit.Enabled,
		"缺省零值=关（默认关、显式开）")

	saved := config.Current().Server.Admin.Audit.Enabled
	t.Cleanup(func() { config.Current().Server.Admin.Audit.Enabled = saved })

	config.Current().Server.Admin.Audit.Enabled = false
	assert.False(t, auditEnabled(), "false/零值=关")
	config.Current().Server.Admin.Audit.Enabled = true
	assert.True(t, auditEnabled(), "显式 true=开")
}

// TestAuditMiddlewareDisabled enabled=false → 直通零采集（handler 正常执行）。
// 普通 bool 语义下「显式 false」与「TOML 缺省零值」同态——本用例即
// 缺省零值=关的直通覆盖（用户裁定 2026-11-28：默认关）。
func TestAuditMiddlewareDisabled(t *testing.T) {
	setAuditEnabled(t, false)

	fake := &fakeSink{}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Middleware("admin", fake.sink))
	r.POST("/audit-mw-off", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodPost, "/audit-mw-off",
		strings.NewReader(`{"account":"x@t.com"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, "关停审计不得影响业务请求")
	assert.Empty(t, fake.entries(), "关停后应零采集")
}

// TestWriterDropWhenFull 缓冲满丢弃 + 原子计数（不 start：channel 无人消费）。
func TestWriterDropWhenFull(t *testing.T) {
	w := NewWriter()
	for i := 0; i < auditChanBuffer+10; i++ {
		w.Record(model.AuditLog{Route: "drop-test"})
	}
	assert.Equal(t, int64(10), w.drops.Load(), "超缓冲部分应被丢弃并计数")
}

// TestAuditFlushOnRelease 关停 flush 落库（异步 writer 全链路：投递→排空→落库→可查）。
func TestAuditFlushOnRelease(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route LIKE '/audit-flush%'") }
	cleanup()
	t.Cleanup(cleanup)

	setAuditEnabled(t, true)

	// Mount 形态（生产接线同款）：Use 采集中间件 + writer 启动；
	// 释放链登记省略——测试手动调 flush 入口（避免进程级 Release 副作用）
	w := NewWriter()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Middleware("admin", w.Record))
	w.Start()
	r.POST("/audit-flush-test", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodPost, "/audit-flush-test",
		strings.NewReader(`{"account":"flush@t.com","password":"p"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(httptest.NewRecorder(), req)

	// 关停 flush：排空缓冲并落库；幂等（释放链可能重复调用）
	require.NoError(t, w.Flush(context.Background()))
	require.NoError(t, w.Flush(context.Background()))

	entries, total, err := dao.NewAuditLog().List(context.Background(), filter.AuditLog{Route: "/audit-flush-test"}, 0, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Len(t, entries, 1)
	assert.Equal(t, "admin", entries[0].Port)
	assert.Equal(t, "flush@t.com", entries[0].Account)
	assert.Equal(t, `{"account":"flush@t.com","password":"****"}`, entries[0].BodyDigest)
}

// lockedBuffer 并发安全的日志缓冲（slog handler 可能被多 goroutine 打）。
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// TestAuditFlushRespectsCtx flush 尊重释放链 ctx（入参 ctx 此前被
// 忽略、persist 恒 Background——释放链 15s 预算无从传导）：已取消 ctx →
// 排空落库走 SaveAudits(ctx) 快速失败 → 既有丢批 error 日志路径（不挂起、
// flush 仍返回 nil）；正常 ctx 对照排空落库成功。
func TestAuditFlushRespectsCtx(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route LIKE '/audit-flush-ctx%'") }
	cleanup()
	t.Cleanup(cleanup)

	// 捕获 persist 的丢批 error 日志（默认 logger 字段级保存/恢复防泄漏）
	var logBuf lockedBuffer
	savedLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelError})))
	t.Cleanup(func() { slog.SetDefault(savedLogger) })

	t.Run("已取消 ctx：丢批记 error 且不挂起", func(t *testing.T) {
		w := NewWriter()
		for i := 0; i < 3; i++ {
			w.Record(model.AuditLog{Port: "admin", Route: "/audit-flush-ctx-cancel", Account: "ctx@t.com"})
		}
		// 先投递后 start、flush 紧随其后：500ms tick 窗口与排空路径无交集
		//（确定性——本用例只允许 flushCtx 一条落库路径存在）
		w.Start()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		done := make(chan error, 1)
		go func() { done <- w.Flush(ctx) }()
		select {
		case err := <-done:
			require.NoError(t, err, "flush 自身不返回错误（丢批走日志路径，不挂起不 panic）")
		case <-time.After(5 * time.Second):
			t.Fatal("flush 挂起：已取消 ctx 不得阻塞释放链（SaveAudits 应快速失败走丢批）")
		}

		_, total, err := dao.NewAuditLog().List(context.Background(), filter.AuditLog{Route: "/audit-flush-ctx-cancel"}, 0, 10)
		require.NoError(t, err)
		assert.Zero(t, total, "已取消 ctx 下落库应失败丢批，不得落行")

		assert.Contains(t, logBuf.String(), "save batch failed, drop batch",
			"丢批必须经既有 error 日志路径留现场")
	})

	t.Run("正常 ctx 对照：排空落库成功", func(t *testing.T) {
		w := NewWriter()
		for i := 0; i < 2; i++ {
			w.Record(model.AuditLog{Port: "admin", Route: "/audit-flush-ctx-ok", Account: "ctx-ok@t.com"})
		}
		w.Start()
		require.NoError(t, w.Flush(context.Background()))

		_, total, err := dao.NewAuditLog().List(context.Background(), filter.AuditLog{Route: "/audit-flush-ctx-ok"}, 0, 10)
		require.NoError(t, err)
		assert.Equal(t, int64(2), total, "正常 ctx 下排空落库应成功")
	})
}

// TestWriterTickerFlush writer 全形态直测：中间件挂载 + 500ms tick 自动批量
// 落库（不依赖显式 flush）。原 Mount 全形态用例随装配形态改写——工厂接线
// （创建/启动/释放链登记）在 modules/audit/module.go Register，进程级释放
// 冒烟归收尾双态验证。
func TestWriterTickerFlush(t *testing.T) {
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, dao.SetupAuditTablesForTest())
	cleanup := func() { db.Exec("DELETE FROM audit_logs WHERE route LIKE '/audit-mount%'") }
	cleanup()
	t.Cleanup(cleanup)

	setAuditEnabled(t, true)

	gin.SetMode(gin.TestMode)
	w := NewWriter()
	w.Start()
	r := gin.New()
	r.Use(Middleware("admin", w.Record))
	r.POST("/audit-mount-test", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodPost, "/audit-mount-test",
		strings.NewReader(`{"account":"mount@t.com"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// 500ms tick 攒批落库（宽窗 3s 防慢环境抖动）
	require.Eventually(t, func() bool {
		_, total, err := dao.NewAuditLog().List(context.Background(), filter.AuditLog{Route: "/audit-mount-test"}, 0, 10)
		return err == nil && total == 1
	}, 3*time.Second, 100*time.Millisecond, "500ms tick 应自动批量落库")
}

// TestAuditMiddlewareCollectsOnPanic panic 穿透时审计行仍落（采集 defer 化）
// 且 panic 上抛给 Recovery（职责不夺）；identity 已注入时行仍带身份。
func TestAuditMiddlewareCollectsOnPanic(t *testing.T) {
	setAuditEnabled(t, true)

	fake := &fakeSink{}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Middleware("admin", fake.sink))
	r.POST("/boom", func(c *gin.Context) {
		c.Set(sharedaudit.IdentityKey, sharedaudit.Identity{UserID: 7, Account: "panic@t.com", Role: "admin"})
		panic("unit: boom")
	})

	require.Panics(t, func() {
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/boom", nil))
	})

	entries := fake.entries()
	require.Len(t, entries, 1)
	e := entries[0]
	assert.Equal(t, http.StatusInternalServerError, e.Status, "panic 路径行记 500")
	assert.Equal(t, "/boom", e.Route)
	assert.Equal(t, uint(7), e.UserID, "panic 路径 identity 仍入行")
}

// TestAuditMiddlewarePanicUnderRecovery Recovery 组合链：已写 200 后 panic
// → 响应 500、审计行记 500（对齐 Recovery 终态）、进程不炸。
func TestAuditMiddlewarePanicUnderRecovery(t *testing.T) {
	setAuditEnabled(t, true)

	fake := &fakeSink{}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(Middleware("admin", fake.sink))
	r.POST("/boom2", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
		panic("unit: late boom")
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/boom2", nil))

	// 响应已提交（200 头已发出），Recovery 无法改写——客户端终态 200；
	// 审计行记 500 是 panic 的语义标记（与未写响应场景的 500 终态一致），
	// 非 HTTP 响应镜像。
	assert.Equal(t, http.StatusOK, w.Code, "已写 200 后 panic：响应已提交，Recovery 不改写")
	entries := fake.entries()
	require.Len(t, entries, 1)
	assert.Equal(t, http.StatusInternalServerError, entries[0].Status, "panic 行记 500（语义标记，与响应提交态无关）")
}
