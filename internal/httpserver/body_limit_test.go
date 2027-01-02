package httpserver

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/testhelper"
)

// setBodyLimit 轻档初始化后把请求体上限设为 n。config.Current() 返回可变
// 指针，泄漏会污染同进程其他用例——复位挂 t.Cleanup。
func setBodyLimit(t *testing.T, n int64) {
	t.Helper()

	require.NoError(t, testhelper.SetupTest(), "SetupTest 应成功")

	saved := config.Current().Server.MaxBodyBytes
	t.Cleanup(func() { config.Current().Server.MaxBodyBytes = saved })
	config.Current().Server.MaxBodyBytes = n
}

// bodyLimitEngine 构造只挂 BodyLimit 的测试引擎，/x 同时注册 GET 与 POST。
func bodyLimitEngine(handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(BodyLimit())
	r.GET("/x", handler)
	r.POST("/x", handler)
	return r
}

// TestBodyLimitRejectsKnownLengthOverLimit 已知长度超限：三种内容类型一律 413，处理器不被调用。
func TestBodyLimitRejectsKnownLengthOverLimit(t *testing.T) {
	setBodyLimit(t, 16)
	called := false
	r := bodyLimitEngine(func(c *gin.Context) { called = true; c.Status(http.StatusOK) })

	payload := bytes.NewReader(bytes.Repeat([]byte("a"), 17))
	for _, ct := range []string{"application/json", "application/x-www-form-urlencoded", "multipart/form-data; boundary=b"} {
		req := httptest.NewRequest(http.MethodPost, "/x", payload)
		req.Header.Set("Content-Type", ct)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code, ct)
	}
	assert.False(t, called, "超限请求不得到达处理器")
}

// TestBodyLimitUnknownLengthOverLimit 未知长度（chunked）：读到上限即 413。
func TestBodyLimitUnknownLengthOverLimit(t *testing.T) {
	setBodyLimit(t, 16)
	r := bodyLimitEngine(func(c *gin.Context) { c.Status(http.StatusOK) })
	// 包装成匿名 io.Reader：httptest 对它置 ContentLength=-1
	req := httptest.NewRequest(http.MethodPost, "/x", struct{ io.Reader }{bytes.NewReader(bytes.Repeat([]byte("a"), 32))})
	require.Equal(t, int64(-1), req.ContentLength, "构造自证：长度未知")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
}

// TestBodyLimitAllowsExactLimit 恰好等于上限：放行，处理器读到完整请求体。
func TestBodyLimitAllowsExactLimit(t *testing.T) {
	setBodyLimit(t, 16)
	var got int
	var gotLength int64
	r := bodyLimitEngine(func(c *gin.Context) {
		gotLength = c.Request.ContentLength
		b, err := io.ReadAll(c.Request.Body)
		assert.NoError(t, err, "处理器读取请求体不应出错")
		got = len(b)
		c.Status(http.StatusOK)
	})

	payload := bytes.Repeat([]byte("a"), 16)
	req := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(payload))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, len(payload), got, "处理器应读到完整请求体")
	assert.Equal(t, int64(len(payload)), gotLength, "处理器看到的 ContentLength 应为实际长度")
}

// TestBodyLimitUnknownLengthWithinLimit 长度未知（chunked）且未超限：放行，
// 处理器读到完整请求体，ContentLength 置为实际长度。
func TestBodyLimitUnknownLengthWithinLimit(t *testing.T) {
	setBodyLimit(t, 16)
	var got int
	var gotLength int64
	r := bodyLimitEngine(func(c *gin.Context) {
		gotLength = c.Request.ContentLength
		b, err := io.ReadAll(c.Request.Body)
		assert.NoError(t, err, "处理器读取请求体不应出错")
		got = len(b)
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/x", struct{ io.Reader }{bytes.NewReader(bytes.Repeat([]byte("a"), 16))})
	require.Equal(t, int64(-1), req.ContentLength, "构造自证：长度未知")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, 16, got, "处理器应读到完整请求体")
	assert.Equal(t, int64(16), gotLength, "ContentLength 应置为实际长度")
}

// TestBodyLimitSkipsBodylessRequests 无请求体的请求直接放行、不读取。
// 真实服务端请求的 Body 恒非 nil（无体即 http.NoBody）；程序内直接构造的
// 请求 Body 可能为 nil——读取会 panic。
func TestBodyLimitSkipsBodylessRequests(t *testing.T) {
	setBodyLimit(t, 1)
	r := bodyLimitEngine(func(c *gin.Context) { c.Status(http.StatusOK) })

	// httptest 经 http.ReadRequest 构造，无体 GET 的 Body 为 http.NoBody
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	require.True(t, req.Body == nil || req.Body == http.NoBody, "构造自证：无请求体")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	req = httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Body = nil
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code, "Body 为 nil 的请求同样放行")
}

// TestBodyLimitFallsBackToDefaultWhenUnset 未配置（0）时回落缺省上限：10MiB 的体放行，多 1 字节 413。
func TestBodyLimitFallsBackToDefaultWhenUnset(t *testing.T) {
	setBodyLimit(t, 0)
	r := bodyLimitEngine(func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(make([]byte, config.DefaultMaxBodyBytes))))
	assert.Equal(t, http.StatusOK, w.Code, "恰为缺省上限的请求体应放行")

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(make([]byte, config.DefaultMaxBodyBytes+1))))
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code, "超出缺省上限 1 字节应 413")
}

// TestBodyLimitRejectsReadError 读取中途出错（如连接中断）：400，处理器不被调用。
func TestBodyLimitRejectsReadError(t *testing.T) {
	setBodyLimit(t, 16)
	called := false
	r := bodyLimitEngine(func(c *gin.Context) { called = true; c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodPost, "/x", io.NopCloser(errReader{}))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.False(t, called, "读取出错的请求不得到达处理器")
}

// TestBodyLimitRejectsWithBareStatus 拒绝应答只带状态码、不带响应体（协议级应答，与 CORS 预检同级）。
func TestBodyLimitRejectsWithBareStatus(t *testing.T) {
	setBodyLimit(t, 16)
	r := bodyLimitEngine(func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(bytes.Repeat([]byte("a"), 17)))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	assert.Empty(t, w.Body.String(), "413 应答不带响应体")
}

// TestBodyLimitReadsLimitPerRequest 上限每次请求读取：热重载是整份配置原子
// 替换（config.Swap 换指针），挂载后的引擎不缓存旧值——换上新配置后，
// 下一个请求即按新上限判定。
func TestBodyLimitReadsLimitPerRequest(t *testing.T) {
	setBodyLimit(t, 16)
	r := bodyLimitEngine(func(c *gin.Context) { c.Status(http.StatusOK) })

	post := func(n int) int {
		req := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(bytes.Repeat([]byte("a"), n)))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}
	require.Equal(t, http.StatusRequestEntityTooLarge, post(32), "上限 16：32 字节超限")

	before := config.Current()
	t.Cleanup(func() { config.Swap(before) })
	reloaded := *before
	reloaded.Server.MaxBodyBytes = 64
	config.Swap(&reloaded)

	assert.Equal(t, http.StatusOK, post(32), "换上新配置后的下一个请求应按新上限放行")
}

// errReader 读取即出错的请求体（模拟连接中途断开）。
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

// countingBody 统计底层被读取的字节数（并发安全，满足 -race）。
type countingBody struct {
	io.Reader
	read atomic.Int64
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.read.Add(int64(n))
	return n, err
}

func (b *countingBody) Close() error { return nil }

// TestBodyLimitRejectionLoggedByAccessLog 仅错误访问日志模式下，被上限件
// 拒绝的 413（已知长度与未知长度）和读取出错的 400 同样落访问日志，且包含拒绝原因。
func TestBodyLimitRejectionLoggedByAccessLog(t *testing.T) {
	setBodyLimit(t, 16)

	var buf bytes.Buffer
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.HttpLogger(middleware.HttpLoggerOption{
		Logger:    slog.New(slog.NewTextHandler(&buf, nil)),
		OnlyError: true,
	}))
	r.Use(BodyLimit())
	r.POST("/x", func(c *gin.Context) { c.Status(http.StatusOK) })

	// 已知长度超限（17 字节）
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(bytes.Repeat([]byte("a"), 17))))
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)

	// 长度未知超限（32 字节）
	w = httptest.NewRecorder()
	reqUnknown := httptest.NewRequest(http.MethodPost, "/x", struct{ io.Reader }{bytes.NewReader(bytes.Repeat([]byte("a"), 32))})
	require.Equal(t, int64(-1), reqUnknown.ContentLength, "构造自证：长度未知")
	r.ServeHTTP(w, reqUnknown)
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)

	// 读取出错
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/x", io.NopCloser(errReader{})))
	assert.Equal(t, http.StatusBadRequest, w.Code)

	logs := buf.String()
	assert.Equal(t, 3, strings.Count(logs, "[POST] /x"), "三条被拒请求均应落访问日志")
	assert.Equal(t, 2, strings.Count(logs, "[STATUS] 413"), "两条超限应记录 413 状态")
	assert.Equal(t, 1, strings.Count(logs, "[STATUS] 400"), "读取出错应记录 400 状态")
	assert.Contains(t, logs, "request body exceeds limit", "访问日志应含超限的拒绝原因")
	assert.Contains(t, logs, "read request body failed", "访问日志应含读取出错的拒绝原因")
}

// TestBodyLimitRejectionBodyNotReread 被上限件拒绝后清空请求体引用，访问
// 日志在链解时读取请求体不会把超限体读回内存：已知长度超限底层零读取，
// 长度未知超限只读上限加 1 字节。
func TestBodyLimitRejectionBodyNotReread(t *testing.T) {
	setBodyLimit(t, 16)

	var buf bytes.Buffer
	gin.SetMode(gin.TestMode)
	r := gin.New()
	// 关闭 OnlyError 确保访问日志链解时必然读请求体，独立验证请求体引用已清空
	r.Use(middleware.HttpLogger(middleware.HttpLoggerOption{
		Logger:    slog.New(slog.NewTextHandler(&buf, nil)),
		OnlyError: false,
	}))
	r.Use(BodyLimit())
	r.POST("/x", func(c *gin.Context) { c.Status(http.StatusOK) })

	const oneMiB = 1 << 20

	// 已知长度 1MiB：httptest 用 bytes.NewReader 定 ContentLength 后换 req.Body
	known := &countingBody{Reader: bytes.NewReader(bytes.Repeat([]byte("a"), oneMiB))}
	reqKnown := httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(bytes.Repeat([]byte("a"), oneMiB)))
	require.Equal(t, int64(oneMiB), reqKnown.ContentLength, "构造自证：已知长度 1MiB")
	reqKnown.Body = known
	w := httptest.NewRecorder()
	r.ServeHTTP(w, reqKnown)
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)

	// 长度未知 1MiB：struct{ io.Reader } 包裹使 ContentLength == -1
	unknown := &countingBody{Reader: bytes.NewReader(bytes.Repeat([]byte("a"), oneMiB))}
	reqUnknown := httptest.NewRequest(http.MethodPost, "/x", struct{ io.Reader }{unknown})
	require.Equal(t, int64(-1), reqUnknown.ContentLength, "构造自证：长度未知")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, reqUnknown)
	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)

	assert.Equal(t, int64(0), known.read.Load(), "已知长度超限后底层应零读取")
	assert.Equal(t, int64(17), unknown.read.Load(), "长度未知超限只应读到上限加 1 字节")
	assert.Equal(t, 2, strings.Count(buf.String(), "[STATUS] 413"), "两条超限均应落访问日志")
}

// TestBodyLimitRejectionCarriesReason 拒绝时把原因记入 gin 错误链，且保持只带状态码、空响应体。
func TestBodyLimitRejectionCarriesReason(t *testing.T) {
	setBodyLimit(t, 16)

	var errs []error
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Next()
		for _, e := range c.Errors.ByType(gin.ErrorTypeAny) {
			errs = append(errs, e.Err)
		}
	})
	r.Use(BodyLimit())
	r.POST("/x", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/x", bytes.NewReader(bytes.Repeat([]byte("a"), 17))))

	assert.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	assert.Empty(t, w.Body.String(), "413 应答不带响应体")
	require.Len(t, errs, 1, "错误链应记录一条拒绝原因")
	assert.Contains(t, errs[0].Error(), "request body exceeds limit")
}
