package signatures_test

import (
	"context"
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

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/cache"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
	"server-api/modules/account/openapi/signatures"
	"server-api/shared/facepath"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// signResponse 签名自检响应体（对拍 SignResult 序列化形态）。
type signResponse struct {
	Path        string            `json:"path"`
	Global      map[string]string `json:"global"`
	QueryString map[string]string `json:"qs"`
	Body        string            `json:"body"`
	SignedText  string            `json:"signedText"`
	Signature   string            `json:"signature"`
	Input       string            `json:"input"`
	Success     bool              `json:"success"`
}

// newSignEngine 组装签名自检域真链（facepath 前缀 + 轻链 + 域路由）。
func newSignEngine() *gin.Engine {
	r := gin.New()
	signatures.Register(r)
	return r
}

// seedOpenAPP 播种三方应用行（幂等，用后即清）。
func seedOpenAPP(t *testing.T, appID, secret string) {
	t.Helper()
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	db.Unscoped().Where("app_id = ?", appID).Delete(&model.OpenAPP{})
	require.NoError(t, db.Create(&model.OpenAPP{AppID: appID, AppSecret: secret,
		State: attr.OpenAPPStateNormal}).Error)
	t.Cleanup(func() {
		db.Unscoped().Where("app_id = ?", appID).Delete(&model.OpenAPP{})
	})
}

// postSign 按轻链头约定发一次签名自检请求，返回解析体与原始响应文本。
func postSign(t *testing.T, srv *httptest.Server, appID, ts, nonce string) (signResponse, string) {
	t.Helper()
	path := facepath.Prefix("openapi", "account") + "/signatures"
	req, err := http.NewRequest(http.MethodPost, srv.URL+path, nil)
	require.NoError(t, err)
	req.Header.Set("App-Id", appID)
	req.Header.Set("Api-Version", helper.Version)
	req.Header.Set("Sign-Type", "sha1")
	req.Header.Set("Timestamp", ts)
	req.Header.Set("Nonce", nonce)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "签名自检应可答：%s", raw)

	var body signResponse
	require.NoError(t, json.Unmarshal(raw, &body))
	return body, string(raw)
}

// TestSignResponseMasksAppSecret 签名自检响应密钥掩码（收尾字符可见 +
// 中间 ****）：响应体与 signedText 均不得泄露完整 AppSecret；signature
// 仍为真值计算结果（自检语义保留）；短密钥（≤4）全掩。
func TestSignResponseMasksAppSecret(t *testing.T) {
	dao.SetupAccountTablesForTest()
	ctx := context.Background()

	// OpenAPP 缓存双清（首尾）：防历史键残留与本用例残留跨轮传播
	require.NoError(t, cache.NewOpenAPP().ClearAll(ctx))
	t.Cleanup(func() { _ = cache.NewOpenAPP().ClearAll(ctx) })

	const longSecret = "longsecret12345678" // 尾 4 位 5678
	seedOpenAPP(t, "mask-app-long", longSecret)
	seedOpenAPP(t, "mask-app-short", "xy9z")

	gin.SetMode(gin.TestMode)
	srv := httptest.NewServer(newSignEngine())
	t.Cleanup(srv.Close)

	ts := fmt.Sprintf("%d", time.Now().Unix())

	// 长密钥：掩码为 ****+尾 4 位，自检签名仍可对拍
	body, raw := postSign(t, srv, "mask-app-long", ts, "nonce-mask-long")
	assert.NotContains(t, raw, longSecret, "响应体不得含完整 AppSecret")
	assert.Equal(t, "****5678", body.Global["appSecret"], "appSecret 应为收尾 4 位可见掩码")
	assert.NotContains(t, body.SignedText, longSecret, "signedText 拼接串不得含完整密钥")

	expect := helper.Sign("mask-app-long", longSecret, ts, "nonce-mask-long",
		facepath.Prefix("openapi", "account")+"/signatures", nil, "")
	assert.Equal(t, expect.Signature, body.Signature, "自检语义保留：signature 与真值规范串计算一致")

	// 短密钥（≤4）：全掩
	short, shortRaw := postSign(t, srv, "mask-app-short", ts, "nonce-mask-short")
	assert.NotContains(t, shortRaw, "xy9z", "短密钥同样不得泄露")
	assert.Equal(t, "****", short.Global["appSecret"], "≤4 位密钥应全掩")
}
