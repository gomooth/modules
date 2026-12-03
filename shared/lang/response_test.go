package lang

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/restful"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/shared/ecode"
)

func captureDefaultLog(t *testing.T) *bytes.Buffer {
	t.Helper()

	var buf bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(orig) })
	return &buf
}

func probeResponse(t *testing.T, i18n bool, handle func(rru restful.IResponse)) (int, string, http.Header) {
	t.Helper()

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Any("/probe", func(c *gin.Context) {
		handle(NewResponse(c, i18n))
	})

	srv := httptest.NewServer(router)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/probe")
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body), resp.Header
}

// TestNewResponseHidesCodelessInternalError 不带业务码且 HTTP 5xx 的内部错误
// 到达响应层时统一返回通用文案、不泄露原文，原文与调用栈记入错误日志。
func TestNewResponseHidesCodelessInternalError(t *testing.T) {
	const internal = "user roles is empty"
	buf := captureDefaultLog(t)

	cases := []struct {
		name    string
		handle  func(r restful.IResponse)
		wantLog string
	}{
		{
			name:    "WithError",
			handle:  func(r restful.IResponse) { r.WithError(xerror.New(internal)) },
			wantLog: internal,
		},
		{
			name:    "WithErrorData",
			handle:  func(r restful.IResponse) { r.WithErrorData(xerror.New(internal), map[string]int{"a": 1}) },
			wantLog: internal,
		},
		{
			name:    "Delete",
			handle:  func(r restful.IResponse) { r.Delete(xerror.New(internal)) },
			wantLog: internal,
		},
		{
			name: "SetHeader链式",
			handle: func(r restful.IResponse) {
				r.SetHeader("Cache-Control", "no-store").WithError(xerror.New(internal))
			},
			wantLog: internal,
		},
		{
			name: "包装的无码错误",
			handle: func(r restful.IResponse) {
				r.WithError(xerror.Wrap(errors.New("sql: connection refused"), "load user failed"))
			},
			wantLog: "sql: connection refused",
		},
		{
			name:   "Post实体为空",
			handle: func(r restful.IResponse) { r.Post(nil) },
		},
		{
			name:   "Put实体为空",
			handle: func(r restful.IResponse) { r.Put(nil) },
		},
	}

	for _, i18n := range []bool{false, true} {
		for _, c := range cases {
			t.Run(fmt.Sprintf("i18n=%t/%s", i18n, c.name), func(t *testing.T) {
				buf.Reset()
				status, body, header := probeResponse(t, i18n, c.handle)

				assert.Equal(t, http.StatusInternalServerError, status)
				assert.Contains(t, body, `"code":500`)
				assert.Contains(t, body, xcode.InternalServerError.String())
				assert.Equal(t, "500", header.Get(restful.ErrorCodeHeaderKey))
				for _, s := range []string{internal, "sql: connection refused", "must has response entity"} {
					assert.NotContains(t, body, s, "响应体不得含内部原文")
				}
				if c.wantLog != "" {
					out := buf.String()
					assert.Contains(t, out, "level=ERROR")
					assert.Contains(t, out, "internal error without error code reached response layer")
					assert.Contains(t, out, "stack=")
					assert.Contains(t, out, c.wantLog, "原文应进错误日志")
				}
			})
		}
	}

	t.Run("WithErrorData保留错误数据头", func(t *testing.T) {
		buf.Reset()
		_, _, header := probeResponse(t, false, func(r restful.IResponse) {
			r.WithErrorData(xerror.New(internal), map[string]int{"a": 1})
		})
		assert.Equal(t, `{"a":1}`, header.Get(restful.ErrorDataHeaderKey))
	})

	t.Run("Delete成功返回204", func(t *testing.T) {
		buf.Reset()
		status, _, _ := probeResponse(t, false, func(r restful.IResponse) {
			r.Delete(nil)
		})
		assert.Equal(t, http.StatusNoContent, status)
	})

	t.Run("Request为空时不panic并写错误日志", func(t *testing.T) {
		buf.Reset()
		gin.SetMode(gin.TestMode)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		require.Nil(t, c.Request, "构造自证：gin.Context.Request 为 nil")

		require.NotPanics(t, func() {
			NewResponse(c, false).WithError(xerror.New(internal))
		})
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.NotContains(t, rec.Body.String(), internal, "响应体不得含内部原文")
		out := buf.String()
		assert.Contains(t, out, "level=ERROR")
		assert.Contains(t, out, "internal error without error code reached response layer")
		assert.Contains(t, out, "stack=")
		assert.Contains(t, out, internal)
	})
}

// TestNewResponseKeepsCodedAndClientErrors 带业务码的错误（含 400 参数校验
// 与带码 5xx 业务错误）和无业务码的 4xx 原样返回、不记错误日志；非 XError
// 走依赖包既有兜底。
func TestNewResponseKeepsCodedAndClientErrors(t *testing.T) {
	buf := captureDefaultLog(t)

	cases := []struct {
		name     string
		err      error
		wantCode int
		wantMsg  string
		wantHead string
	}{
		{
			name:     "带码的 400 参数校验文案",
			err:      xerror.NewXCode(xcode.RequestParamError, "帐号不能为空"),
			wantCode: http.StatusBadRequest,
			wantMsg:  "帐号不能为空",
			wantHead: "400",
		},
		{
			name:     "带码的 5xx 业务错误",
			err:      xerror.NewXCode(ecode.ErrorSavedData),
			wantCode: http.StatusInternalServerError,
			wantMsg:  "数据保存失败",
			wantHead: "10004",
		},
		{
			name:     "包装后带码",
			err:      xerror.WrapWithXCode(errors.New("dup key"), ecode.ErrorSavedData),
			wantCode: http.StatusInternalServerError,
			wantMsg:  "数据保存失败",
			wantHead: "10004",
		},
		{
			name:     "无码的 4xx",
			err:      xerror.New("请稍后重试").WithHttpStatus(http.StatusBadRequest),
			wantCode: http.StatusBadRequest,
			wantMsg:  "请稍后重试",
			wantHead: "-1",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			buf.Reset()
			status, body, header := probeResponse(t, false, func(r restful.IResponse) {
				r.WithError(c.err)
			})

			assert.Equal(t, c.wantCode, status)
			assert.Contains(t, body, c.wantMsg)
			assert.Equal(t, c.wantHead, header.Get(restful.ErrorCodeHeaderKey))
			assert.NotContains(t, buf.String(), "level=ERROR", "带码与无码 4xx 不换文案、不记错误日志")
		})
	}

	t.Run("非XError由依赖包兜底", func(t *testing.T) {
		buf.Reset()
		status, body, _ := probeResponse(t, false, func(r restful.IResponse) {
			r.WithError(errors.New("raw failure"))
		})

		assert.Equal(t, http.StatusInternalServerError, status)
		assert.NotContains(t, body, "raw failure")
	})
}
