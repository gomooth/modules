// state.go OIDC 授权状态机：发起授权时生成一次性 state/nonce/
// PKCE verifier，载荷 JSON 落主 Redis（TTL 5 分钟）；回调按用途探查/原子消费。
// Redis 未启用或不可用一律折 11011（SessionRedisDisabled）——绝不降级为无
// 状态明文 state 或进程内 map（多实例失效 + CSRF 防线失守）。

package oidc

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/gomooth/xerror"
	goredis "github.com/redis/go-redis/v9"

	"server-api/internal/global"
	moecode "server-api/modules/account/internal/ecode"
)

// stateKeyPrefix 状态键前缀（键 = stateKeyPrefix + state 令牌）。
const stateKeyPrefix = "oidc:state:"

// stateTTL 授权状态存活窗口：浏览器跳转 IdP 完成认证再回跳，5 分钟足够。
const stateTTL = 5 * time.Minute

// stateTokenLen 随机令牌字节数（base64url 编码后 43 字符）。
const stateTokenLen = 32

// purpose 授权用途（state 载荷 purpose 字段值域）。
const (
	purposeLogin = "login" // 公开登录发起
	purposeBind  = "bind"  // 已登录用户主动绑定发起（bindUserId=发起者）
)

// statePayload 一次授权的状态载荷（JSON 字段名即 Redis 载荷契约）。
type statePayload struct {
	// Purpose 用途：login（公开登录）/ bind（已登录绑定，BindUserID 必填）
	Purpose string `json:"purpose"`
	// ProviderID 发起时的身份源 ID
	ProviderID uint `json:"providerId"`
	// RedirectURI 校验通过的回调地址（换票只认这份，不信回调请求重传）
	RedirectURI string `json:"redirectUri"`
	// CodeVerifier PKCE code_verifier（S256 挑战派生自它）
	CodeVerifier string `json:"codeVerifier"`
	// Nonce id_token 防重放比对值
	Nonce string `json:"nonce"`
	// BindUserID bind 用途的发起者用户 ID（login 恒 0）
	BindUserID uint `json:"bindUserId"`
	// CreatedAt 发起时刻（诊断用，过期由 TTL 保证）
	CreatedAt time.Time `json:"createdAt"`
}

// stateRedisClient 主 Redis 客户端取用缝：默认 global.Redis().Get(default
// 连接)（生产唯一路径）；测试换 miniredis（与 ClientFactory 同族的函数缝
// 先例）。非测试代码严禁赋值。
var stateRedisClient = func() (*goredis.Client, error) {
	return global.Redis().Get(global.RedisDefault)
}

// stateClient 取主 Redis 客户端：不可用折 11011（发起与回调同罚，绝不降级），
// 失败原因留日志供排障。
func stateClient(ctx context.Context) (*goredis.Client, error) {
	client, err := stateRedisClient()
	if err != nil {
		slog.WarnContext(ctx, "oidc: 主 Redis 不可用，授权状态存取拒绝", "err", err)
		return nil, xerror.NewXCode(moecode.SessionRedisDisabled)
	}
	return client, nil
}

// randomToken 32 字节密码学随机数的 base64url 形态（Go 1.20+ crypto/rand
// Read 恒成功，无需错误分支）。
func randomToken() string {
	b := make([]byte, stateTokenLen)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// SaveState 写入授权状态（发起授权时；TTL 5 分钟自动过期）。
func SaveState(ctx context.Context, token string, payload *statePayload) error {
	client, err := stateClient(ctx)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return xerror.Wrap(err, "oidc: 序列化授权状态失败")
	}
	if err := client.Set(ctx, stateKeyPrefix+token, raw, stateTTL).Err(); err != nil {
		slog.WarnContext(ctx, "oidc: 写入授权状态失败", "err", err)
		return xerror.NewXCode(moecode.SessionRedisDisabled)
	}
	return nil
}

// GetState 探查授权状态（不删除——bind 回调先鉴权后消费的依据）：不存在或
// 载荷损坏返回 (nil, nil)，由调用方折 11032；Redis 故障折 11011。
func GetState(ctx context.Context, token string) (*statePayload, error) {
	client, err := stateClient(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := client.Get(ctx, stateKeyPrefix+token).Result()
	if err != nil {
		if goredis.Nil == err {
			return nil, nil
		}
		slog.WarnContext(ctx, "oidc: 探查授权状态失败", "err", err)
		return nil, xerror.NewXCode(moecode.SessionRedisDisabled)
	}
	return decodeStatePayload(ctx, raw), nil
}

// ConsumeState 原子消费授权状态（Redis GETDEL——并发重放恰一路成功）：已被
// 消费/不存在/载荷损坏返回 (nil, nil)，由调用方折 11032。
func ConsumeState(ctx context.Context, token string) (*statePayload, error) {
	client, err := stateClient(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := client.GetDel(ctx, stateKeyPrefix+token).Result()
	if err != nil {
		if goredis.Nil == err {
			return nil, nil
		}
		slog.WarnContext(ctx, "oidc: 消费授权状态失败", "err", err)
		return nil, xerror.NewXCode(moecode.SessionRedisDisabled)
	}
	return decodeStatePayload(ctx, raw), nil
}

// DeleteState 作废授权状态（bind 回调 CSRF 场景——归属不符即销毁，杜绝
// 前端拿失效状态重试）。
func DeleteState(ctx context.Context, token string) error {
	client, err := stateClient(ctx)
	if err != nil {
		return err
	}
	if err := client.Del(ctx, stateKeyPrefix+token).Err(); err != nil {
		slog.WarnContext(ctx, "oidc: 作废授权状态失败", "err", err)
		return xerror.NewXCode(moecode.SessionRedisDisabled)
	}
	return nil
}

// decodeStatePayload 载荷反序列化：损坏即视为无状态（一次性语义下与过期
// 同罚 11032），不泄露差异。
func decodeStatePayload(ctx context.Context, raw string) *statePayload {
	var payload statePayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		slog.WarnContext(ctx, "oidc: 授权状态载荷损坏，按无状态处理", "err", err)
		return nil
	}
	return &payload
}
