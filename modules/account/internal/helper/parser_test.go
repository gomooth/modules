package helper

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/jwt/jwtstore"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
)

// TestParseAdminAccessUser 独立管理端 Bearer 解析（公开回调入口，无 guard
// 链可用）：stateless 形态五分支——合法成功、缺失头/过期/user 面/refresh
// 拒绝；stateful 形态撤销分支——miniredis 注入 AdminSessionStoreClient
// （AdminStatefulStore 的构造源），Check 失败即拒（照 statefulAdminGuard
// 的 JWTStatefulWith 校验语义）。SessionMode 启动期缓存经
// ResetSessionModeForTest 复位（count=2 幂等配套，先例 jwt_option）。
func TestParseAdminAccessUser(t *testing.T) {
	ResetSessionModeForTest()
	t.Cleanup(ResetSessionModeForTest)

	const (
		parseUserID  = uint(41001)
		parseAccount = "parse-admin@t.com"
	)

	// buildAdminToken 签发 admin 面 access token：builder 段追加/覆盖构造项
	// （WithExtendData 同键覆盖面标识），token 段做构建后调整（负时长制造过期
	// ——builder 的 WithExpiration 仅接受正值，负值被 Build 跳过回退默认 24h）。
	buildAdminToken := func(builder func(*jwt.TokenBuilder), after func(jwt.IToken)) string {
		t.Helper()
		b := jwt.NewTokenBuilder([]byte(global.Config().App.Secret), httpcontext.User{
			ID:      parseUserID,
			Account: parseAccount,
			Name:    "回调解析",
			Roles:   []httpcontext.IRole{attr.RoleSuper},
		}).
			WithIssuer(global.Config().App.ID).
			WithExtendData("face", "admin").
			WithExpiration(AccessTokenTTL())
		if builder != nil {
			builder(b)
		}
		tk, err := b.Build()
		require.NoError(t, err)
		if after != nil {
			after(tk)
		}
		tokenStr, err := tk.ToString(t.Context())
		require.NoError(t, err)
		return tokenStr
	}

	// newBearerCtx 携 Authorization 头的 gin 测试上下文（token 空=缺失头形态）。
	newBearerCtx := func(tokenStr string) *gin.Context {
		t.Helper()
		gin.SetMode(gin.TestMode)
		gtx, _ := gin.CreateTestContext(httptest.NewRecorder())
		req := httptest.NewRequest(http.MethodGet, "/admin/account/oidc/callback", nil)
		if tokenStr != "" {
			req.Header.Set(jwt.AuthorizationHeaderKey, jwt.AuthorizationValue(tokenStr))
		}
		req.RemoteAddr = "203.0.113.40:5678"
		gtx.Request = req
		return gtx
	}

	t.Run("合法admin_access_token成功", func(t *testing.T) {
		tokenStr := buildAdminToken(nil, nil)
		user, err := ParseAdminAccessUser(newBearerCtx(tokenStr))
		require.NoError(t, err)
		require.NotNil(t, user)
		assert.Equal(t, parseUserID, user.ID)
		assert.Equal(t, parseAccount, user.Account)
		assert.Equal(t, "admin", user.Extend["face"])
	})

	t.Run("缺失头拒绝", func(t *testing.T) {
		_, err := ParseAdminAccessUser(newBearerCtx(""))
		assert.Error(t, err, "缺失 Authorization 头应拒绝")
	})

	t.Run("过期token拒绝", func(t *testing.T) {
		tokenStr := buildAdminToken(nil, func(tk jwt.IToken) { tk.SetDuration(-time.Minute) })
		_, err := ParseAdminAccessUser(newBearerCtx(tokenStr))
		assert.Error(t, err, "过期 token 应拒绝")
	})

	t.Run("user面token拒绝", func(t *testing.T) {
		tokenStr := buildAdminToken(func(b *jwt.TokenBuilder) { b.WithExtendData("face", "user") }, nil)
		_, err := ParseAdminAccessUser(newBearerCtx(tokenStr))
		assert.Error(t, err, "user 面 token 不得过 admin 解析入口（面绑定）")
	})

	t.Run("refresh_token拒绝", func(t *testing.T) {
		tokenStr := buildAdminToken(func(b *jwt.TokenBuilder) { b.WithTokenType(jwt.TokenTypeRefresh) }, nil)
		_, err := ParseAdminAccessUser(newBearerCtx(tokenStr))
		assert.Error(t, err, "refresh token 不得作为访问凭证")
	})

	// stateful 形态：token 需在会话 store 存活（Check 命中）；Clean 后同串
	// token 被拒（撤销语义）。全局客户端与形态配置保存/复位（testing-standard
	// 全局态清理）。
	t.Run("stateful撤销token拒绝", func(t *testing.T) {
		mr := miniredis.RunT(t)
		client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })

		savedClient := global.AdminSessionStoreClient
		savedMode := global.Config().App.SessionMode
		t.Cleanup(func() {
			global.AdminSessionStoreClient = savedClient
			global.Config().App.SessionMode = savedMode
			ResetSessionModeForTest()
		})
		global.AdminSessionStoreClient = client
		global.Config().App.SessionMode = SessionModeStateful
		ResetSessionModeForTest()

		store := jwtstore.NewMultiRedisStore(client)
		tokenStr := buildAdminToken(func(b *jwt.TokenBuilder) {
			b.WithExpiration(SessionAbsoluteTTL)
			b.WithIdleTTL(SessionIdleTTL)
			b.WithStatefulStore(store)
		}, nil)

		user, err := ParseAdminAccessUser(newBearerCtx(tokenStr))
		require.NoError(t, err, "store 存活的有状态 token 应通过")
		require.NotNil(t, user)
		assert.Equal(t, parseUserID, user.ID)

		require.NoError(t, store.Clean(t.Context(), parseUserID))
		_, err = ParseAdminAccessUser(newBearerCtx(tokenStr))
		assert.Error(t, err, "撤销（Clean）后同串 token 应被拒")
	})
}
