package file

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/restful"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
)

func doProbe(t *testing.T, req *http.Request) (*http.Response, string) {
	t.Helper()

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, string(body)
}

func postMultipart(t *testing.T, url string, headers map[string]string) (*http.Response, string) {
	t.Helper()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", "a.png")
	require.NoError(t, err)
	_, err = part.Write([]byte("fake-png"))
	require.NoError(t, err)
	require.NoError(t, w.Close())

	req, err := http.NewRequest(http.MethodPost, url, &buf)
	require.NoError(t, err)
	req.Header.Set("Content-Type", w.FormDataContentType())
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return doProbe(t, req)
}

// TestUploadRejectsUnknownBusinessWith400 三个上传通道在请求层拒绝未知的
// business 路径参数，返回 400 参数错误而非落到服务层默认分支出 500。
func TestUploadRejectsUnknownBusinessWith400(t *testing.T) {
	require.NoError(t, global.InitIDGen(1))
	t.Cleanup(global.ResetIDGenForTest)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	Register(router.Group("/admin/account"))
	srv := httptest.NewServer(router)
	defer srv.Close()

	assertBadBusiness := func(t *testing.T, resp *http.Response, body string) {
		t.Helper()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "非法 business 应 400，响应：%s", body)
		assert.Equal(t, "400", resp.Header.Get(restful.ErrorCodeHeaderKey))
		assert.Contains(t, body, `"code":400`)
		assert.Contains(t, body, "不支持的上传业务")
	}

	t.Run("简单上传", func(t *testing.T) {
		resp, body := postMultipart(t, srv.URL+"/admin/account/files/by-simple/pictures/evil", nil)
		assertBadBusiness(t, resp, body)
	})

	t.Run("base64 上传", func(t *testing.T) {
		req, err := http.NewRequest(
			http.MethodPost,
			srv.URL+"/admin/account/files/by-base64/pictures/evil",
			strings.NewReader(`{"filename":"a.png","format":"image/png","data":"QUFB"}`),
		)
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		resp, body := doProbe(t, req)
		assertBadBusiness(t, resp, body)
	})

	t.Run("分块上传", func(t *testing.T) {
		resp, body := postMultipart(t, srv.URL+"/admin/account/files/by-chunk/pictures/evil", map[string]string{
			"uploader-file-id":      "7",
			"uploader-chunks-total": "3",
			"uploader-chunk-number": "0",
		})
		assertBadBusiness(t, resp, body)
	})
}
