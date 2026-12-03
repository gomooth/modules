package account

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/middleware"
	"github.com/gomooth/utils/userutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/account/adminapi"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/model"
	"server-api/modules/account/userapi"
)

// TestLoginRecordsUTMAttributionHeaders 登录请求携带 Utm-* 广告归因头时，落库的
// 登录审计行的 UTM 五字段应等于请求头解码后的值——归因数据不得在登录链路上
// 静默丢失（控制器改传请求自身的上下文后，服务层不再能从上下文还原请求头）。
// 用户端与管理端两面同构，各验一次。
func TestLoginRecordsUTMAttributionHeaders(t *testing.T) {
	flushLoginRateLimitKeys(t)
	ctx := context.Background()
	if !config.Current().Data.Redis.Enabled {
		t.Skip("redis 未启用（sqlite 开箱形态）——本用例需有状态会话 store")
	}
	require.NoError(t, migrate(ctx))

	db, _ := global.Database().Get("platform")
	gin.SetMode(gin.TestMode)
	router := gin.New()
	// 端口基础链前提（RESTFul 解析依赖 HttpContext 注入的上下文）
	router.Use(middleware.HttpContext())
	userapi.Register(router)
	adminapi.Register(router)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	// 头值为 URL 编码形态（与 apptypes.headerUTM 的 QueryUnescape 解码语义对拍）
	utm := map[string]string{
		"Utm-Source":   "spring%20campaign",
		"Utm-Medium":   "cpc",
		"Utm-Campaign": "newyear",
		"Utm-Term":     "go%20template",
		"Utm-Content":  "banner%20a",
	}
	wantUTM := make(map[string]string, len(utm))
	for k, v := range utm {
		decoded, err := url.QueryUnescape(v)
		require.NoError(t, err)
		wantUTM[k] = decoded
	}

	for _, face := range []struct {
		name    string
		role    attr.Role
		account string
		path    string
	}{
		{"用户端", RoleUser, "utm-attribution-user@t.com", "/user/account/auth/tokens"},
		{"管理端", RoleSuper, "utm-attribution-admin@t.com", "/admin/account/auth/tokens"},
	} {
		t.Run(face.name, func(t *testing.T) {
			account := face.account
			cleanup := func() {
				var ids []uint
				db.Unscoped().Model(&model.User{}).Where("account = ?", account).Pluck("id", &ids)
				if len(ids) > 0 {
					db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{})
					db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{})
					db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserLoginLog{})
					db.Unscoped().Where("id IN ?", ids).Delete(&model.User{})
				}
			}
			cleanup()
			t.Cleanup(cleanup)

			pwdHash, err := userutil.Sum("utm-right-pass-123")
			require.NoError(t, err)
			require.NoError(t, dao.NewUser().Create(ctx,
				[]int8{int8(face.role)},
				&model.User{
					Account:      account,
					Nickname:     "归因头测试",
					Password:     pwdHash,
					State:        1,
					CheckedGenre: uint8(face.role),
				},
				&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount},
			))

			req, err := http.NewRequest(http.MethodPost, srv.URL+face.path,
				strings.NewReader(`{"account":"`+account+`","password":"utm-right-pass-123"}`))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			for k, v := range utm {
				req.Header.Set(k, v)
			}
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, http.StatusCreated, resp.StatusCode, "带归因头的登录应成功（201）")

			var userID uint
			require.NoError(t, db.Model(&model.User{}).Where("account = ?", account).Pluck("id", &userID).Error)
			require.NotZero(t, userID, "构造自证：用户已落库")

			var log model.UserLoginLog
			require.NoError(t, db.Where("user_id = ?", userID).
				Order("id DESC").Limit(1).
				Find(&log).Error, "登录应写入登录审计行")
			require.NotZero(t, log.ID, "登录审计行应存在")

			assert.Equal(t, wantUTM["Utm-Source"], log.UTMSource, "Utm-Source 应按请求头解码后落库")
			assert.Equal(t, wantUTM["Utm-Medium"], log.UTMMedium, "Utm-Medium 应按请求头解码后落库")
			assert.Equal(t, wantUTM["Utm-Campaign"], log.UTMCampaign, "Utm-Campaign 应按请求头解码后落库")
			assert.Equal(t, wantUTM["Utm-Term"], log.UTMTerm, "Utm-Term 应按请求头解码后落库")
			assert.Equal(t, wantUTM["Utm-Content"], log.UTMContent, "Utm-Content 应按请求头解码后落库")
		})
	}
}
