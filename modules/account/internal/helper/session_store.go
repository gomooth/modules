package helper

import (
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/jwt/jwtstore"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/internal/global"
)

// ErrSessionRedisDisabled 会话存储依赖未启用（redis 关闭时登录链的明确
// 错误——登录失败经认证错误码折叠为 401，但错误信息携带依赖指引，排障
// 直见因）。
var ErrSessionRedisDisabled = xerror.NewXCode(xcode.NewWithMessage(4001, "会话存储需启用 redis（[data.redis] enabled=true 后重启）"))

// AdminStatefulStore 管理端有状态 JWT store（多地登录；Redis DB11 键空间，
// 与用户端隔离——同一用户两端登录互不顶号、Clean 不连坐）。
func AdminStatefulStore() (jwt.StatefulStore, error) {
	if global.AdminSessionStoreClient == nil {
		return nil, ErrSessionRedisDisabled
	}
	return jwtstore.NewMultiRedisStore(global.AdminSessionStoreClient), nil
}

// UserStatefulStore 用户端有状态 JWT store（单端登录；Redis DB10 键空间）。
func UserStatefulStore() (jwt.StatefulStore, error) {
	if global.SessionStoreClient == nil {
		return nil, ErrSessionRedisDisabled
	}
	return jwtstore.NewSingleRedisStore(global.SessionStoreClient), nil
}
