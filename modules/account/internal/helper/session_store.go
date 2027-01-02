package helper

import (
	"context"
	"fmt"
	"time"

	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/pkg/http/jwt/jwtstore"
	"github.com/gomooth/xerror"
	goredis "github.com/redis/go-redis/v9"

	"server-api/internal/global"
	ecode "server-api/modules/account/internal/ecode"
)

// ErrSessionRedisDisabled 会话存储依赖未启用（redis 关闭时登录链的明确
// 错误——登录失败经认证错误码折叠为 401，但错误信息携带依赖指引，排障
// 直见因）。码值见 account ecode（11011）。
var ErrSessionRedisDisabled = xerror.NewXCode(ecode.SessionRedisDisabled)

// sessionAdminClient 管理端会话客户端（session:admin 连接）：未注册（redis
// 关闭）折 ErrSessionRedisDisabled——error 折算集中一处，store 构造器与
// 守卫/封禁段共用。
func sessionAdminClient() (*goredis.Client, error) {
	client, err := global.Redis().Get(global.RedisSessionAdmin)
	if err != nil {
		return nil, ErrSessionRedisDisabled
	}
	return client, nil
}

// sessionUserClient 用户端会话客户端（session:user 连接）：语义同上。
func sessionUserClient() (*goredis.Client, error) {
	client, err := global.Redis().Get(global.RedisSessionUser)
	if err != nil {
		return nil, ErrSessionRedisDisabled
	}
	return client, nil
}

// AdminStatefulStore 管理端有状态 JWT store（多地登录；Redis DB11 键空间，
// 与用户端隔离——同一用户两端登录互不顶号、Clean 不连坐）。
func AdminStatefulStore() (jwt.StatefulStore, error) {
	client, err := sessionAdminClient()
	if err != nil {
		return nil, err
	}
	return jwtstore.NewMultiRedisStore(client), nil
}

// UserStatefulStore 用户端有状态 JWT store（单端登录；Redis DB10 键空间）。
func UserStatefulStore() (jwt.StatefulStore, error) {
	client, err := sessionUserClient()
	if err != nil {
		return nil, err
	}
	return jwtstore.NewSingleRedisStore(client), nil
}

// RefreshAdminStatefulStore 管理端 refresh token store（多地并存；Redis DB11
// 的 jwt:refresh: 键前缀，与访问会话键空间隔离——轮换/吊销互不连坐）。
func RefreshAdminStatefulStore() (jwt.StatefulStore, error) {
	client, err := sessionAdminClient()
	if err != nil {
		return nil, err
	}
	return jwtstore.NewMultiRedisStore(client, jwtstore.WithMultiKeyPrefix("jwt:refresh:")), nil
}

// RefreshUserStatefulStore 用户端 refresh token store（单端——新登录 Clean 旧
// refresh 实现软单端；Redis DB10 的 jwt:refresh: 键前缀）。
func RefreshUserStatefulStore() (jwt.StatefulStore, error) {
	client, err := sessionUserClient()
	if err != nil {
		return nil, err
	}
	return jwtstore.NewSingleRedisStore(client, jwtstore.WithSingleKeyPrefix("jwt:refresh:")), nil
}

// RotateMutex per-user 刷新轮换互斥（SETNX TTL 10s）：并发轮换（网络
// 重试双发/窃取者与持有者并发）恰一胜出，败者 fail-secure 拒绝。Redis
// 未启用返回 nil（降级无互斥——开箱形态；多槽面的分叉窗口由该形态
// 自担）。
func RotateMutex(face string) func(ctx context.Context, userID uint) (release func(), acquired bool) {
	client, err := global.Redis().Get(global.RedisDefault)
	if err != nil {
		return nil
	}
	return func(ctx context.Context, userID uint) (func(), bool) {
		key := fmt.Sprintf("auth:rotate:%s:%d", face, userID)
		ok, err := client.SetNX(ctx, key, "1", 10*time.Second).Result()
		if err != nil || !ok {
			return func() {}, false
		}
		return func() { _ = client.Del(context.Background(), key).Err() }, true
	}
}
