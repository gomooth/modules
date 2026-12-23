package openapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/modules/account/internal/helper"
)

// TestSignDebugResponseMasksSecret 调试签名直出与自检端点同款掩码纪律：
// SignDebug 响应不得回吐完整调试密钥（调试对拍走 signature 字段，真值
// 保留；sign_debug_enabled 默认关，但开启即网络可达，泄露面与自检端点
// 同类）。
func TestSignDebugResponseMasksSecret(t *testing.T) {
	const debugSecret = "debugsecret12345678" // 尾 4 位 5678
	oc := &config.Current().Server.OpenAPI
	savedEnabled, savedAppID, savedSecret := oc.SignDebugEnabled, oc.SignDebugAppID, oc.SignDebugSecret
	oc.SignDebugEnabled, oc.SignDebugAppID, oc.SignDebugSecret = true, "debug-mask-app", debugSecret
	t.Cleanup(func() {
		oc.SignDebugEnabled, oc.SignDebugAppID, oc.SignDebugSecret = savedEnabled, savedAppID, savedSecret
	})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(SignDebug())
	r.POST("/x", func(c *gin.Context) { c.Status(http.StatusOK) })
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/x", nil)
	require.NoError(t, err)
	req.Header.Set("App-Id", "debug-mask-app")
	req.Header.Set("Api-Version", helper.Version)
	req.Header.Set("Sign-Type", "sha1")
	req.Header.Set("Timestamp", fmt.Sprintf("%d", time.Now().Unix()))
	req.Header.Set("Nonce", "nonce-debug-mask")
	req.Header.Set("Sign", "whatever")

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	var body struct {
		Global     map[string]string `json:"global"`
		SignedText string            `json:"signedText"`
		Signature  string            `json:"signature"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))

	assert.NotContains(t, string(raw), debugSecret, "调试直出不得含完整密钥")
	assert.Equal(t, "****5678", body.Global["appSecret"], "调试密钥应同款掩码（尾 4 位可见）")
	assert.NotContains(t, body.SignedText, debugSecret, "signedText 不得含完整密钥")
	assert.NotEmpty(t, body.Signature, "调试对拍语义保留：signature 真值仍在")
}
