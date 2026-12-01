package helper

import (
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/jwt/jwtstore"

	"server-api/internal/global"
)

// AdminStatefulStore 管理端有状态 JWT store（多地登录；Redis DB11 键空间，
// 与用户端隔离——同一用户两端登录互不顶号、Clean 不连坐）。
func AdminStatefulStore() jwt.StatefulStore {
	return jwtstore.NewMultiRedisStore(global.AdminSessionStoreClient)
}

// UserStatefulStore 用户端有状态 JWT store（单端登录；Redis DB10 键空间）。
func UserStatefulStore() jwt.StatefulStore {
	return jwtstore.NewSingleRedisStore(global.SessionStoreClient)
}
