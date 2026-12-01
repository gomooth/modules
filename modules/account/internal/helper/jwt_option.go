package helper

import (
	"log/slog"
	"sync"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/memstore"
	"github.com/gin-contrib/sessions/redis"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/middleware"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
)

// 会话窗口常量——克隆者按安全策略需要在此调整后重启
// （guard 单点哲学：会话形态经 [app].session_mode 配置切换，见 SessionMode()）。
//
// SessionMode 会话形态：stateless（默认）= 无状态 access+refresh token
// 双轨——access 短寿命（AccessTokenTTL），过期 401 后凭 refresh token 调
// 刷新端点换新（一次性轮换）；stateful = 有状态滑动过期（Check 命中顺延
// SessionIdleTTL 空闲窗口，token 恒不变零回发）。
//
// SessionAbsoluteTTL 会话绝对上限：stateful 形态为 access claims.exp；
// stateless 形态为 refresh token 寿命（口径共用）。
const (
	SessionModeStateless = "stateless"
	SessionModeStateful  = "stateful"
)

const (
	AccessTokenTTL     = 30 * time.Minute
	SessionIdleTTL     = 2 * time.Hour
	SessionAbsoluteTTL = 7 * 24 * time.Hour
)

// SessionMode 会话形态（[app].session_mode 配置，缺省 stateless；改后需重启）：
// guard 接线、登录签发与刷新链同源读取。**启动期首次调用即定形**（sync.Once
// 缓存）——热重载（watch_config_enabled）改 session_mode 不生效，防止签发与
// guard 两端形态分裂（签出 guard 必拒的 token）。窗口常量的克隆者改点在本文件。
func SessionMode() string {
	sessionModeOnce.Do(func() {
		sessionModeVal = global.Config().App.SessionMode
		if sessionModeVal == "" {
			sessionModeVal = SessionModeStateless
		}
	})
	return sessionModeVal
}

var (
	sessionModeOnce sync.Once
	sessionModeVal  string
)

// JWTOption JWT 相关配置（复析场景：guard 链尾身份注入、缓存层身份解析）
func JWTOption() *jwt.Option {
	return jwt.NewOption(
		[]byte(global.Config().App.Secret),
		attr.NewRole,
	)
}

// SessionStore session 存储
func SessionStore(opt middleware.SessionOption) sessions.Store {
	if global.Config().Data.Redis.Enabled {
		return sessionRedisStore(opt)
	}

	return memstore.NewStore([]byte(global.Config().App.Secret))
}

func sessionRedisStore(opt middleware.SessionOption) sessions.Store {
	store, err := redis.NewStore(
		int(opt.MaxAge.Minutes()), // 有效时间，分钟
		"tcp",
		global.Config().Data.Redis.Addr,
		"", // username
		global.Config().Data.Redis.Password,
		[]byte(global.Config().App.Secret),
	)
	if nil != err {
		slog.Error("session redis store failed", "err", err)
	}

	return store
}

// ResetSessionModeForTest 复位会话形态的启动期缓存（仅测试用：切换形态
// 复验 guard 与签发链；复跑幂等纪律配套 t.Cleanup 使用）。
func ResetSessionModeForTest() {
	sessionModeOnce = sync.Once{}
	sessionModeVal = ""
}
