package helper

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/internal/global"
)

// 管理端用户短期封禁标记：无状态形态的 access 签发后不可吊销（到期的
// access 在寿命内仍可通过验签），禁用/删除/降权后经 Redis 短键把残余窗口
// 压平——守卫链命中标记即 401，即时下线管理端会话。只覆盖管理端（键空间
// 挂 admin 段）；TTL 取 access 寿命加验签宽限，标记只需盖过已签发 token 的
// 残余有效期，到期自然失效不产生长期状态。Redis 未装配或读写瞬断按未封禁
// 降级（可用性优先：登录与刷新防线仍在数据库状态，标记是即时性增强）。

// blockedUserKeyFormat 管理端封禁标记键（per-user 一键，仅 admin 端守卫消费）。
const blockedUserKeyFormat = "account:admin:blocked:%d"

// blockedUserTTL 封禁标记寿命：access 寿命 + 验签宽限——覆盖任意在途
// access 的残余有效期（与「注销残留窗口上限」同口径，见 jwt.md 注销节）。
func blockedUserTTL() time.Duration {
	return AccessTokenTTL() + JWTOption().Leeway()
}

// BlockAdminUser 给管理端用户打短期封禁标记（禁用/删除/降权触发）：命中的
// 无状态 access 立即 401。写失败记 Warn 降级（不打标=本窗口内暂不失效，
// 下次触发或重登恢复）。
func BlockAdminUser(ctx context.Context, userID uint) {
	client := global.AdminSessionStoreClient
	if client == nil {
		return
	}
	key := fmt.Sprintf(blockedUserKeyFormat, userID)
	if err := client.Set(ctx, key, "1", blockedUserTTL()).Err(); err != nil {
		slog.WarnContext(ctx, "block admin user: set marker failed", "user_id", userID, "err", err)
	}
}

// UnblockAdminUser 撤销封禁标记（重新启用触发）：封禁只表达「当前不该在
// 线」，恢复资格即时放行，不等 TTL 自然过期。删除失败记 Warn 降级。
func UnblockAdminUser(ctx context.Context, userID uint) {
	client := global.AdminSessionStoreClient
	if client == nil {
		return
	}
	key := fmt.Sprintf(blockedUserKeyFormat, userID)
	if err := client.Del(ctx, key).Err(); err != nil {
		slog.WarnContext(ctx, "unblock admin user: delete marker failed", "user_id", userID, "err", err)
	}
}

// IsAdminUserBlocked 查询封禁标记：命中即管理端守卫拒绝。查询失败按未封禁
// 降级（可用性优先，不因标记通道瞬断放大成全端不可用）。
func IsAdminUserBlocked(ctx context.Context, userID uint) bool {
	client := global.AdminSessionStoreClient
	if client == nil {
		return false
	}
	n, err := client.Exists(ctx, fmt.Sprintf(blockedUserKeyFormat, userID)).Result()
	if err != nil {
		slog.WarnContext(ctx, "check admin user blocked failed, treat as not blocked", "user_id", userID, "err", err)
		return false
	}
	return n > 0
}

// blockedUserGuard 管理端守卫链封禁段（无状态链专属，面绑定之后、角色段
// 之前）：上下文已登录身份命中封禁标记即 401——错误经 restful 响应体回出
// 业务码，WithError 同时中止请求链；无身份（未登录/身份解析失败）不参与
// 封禁判定，直接放行后续段。有状态链不挂本段（Check 查不到已 Clean 的会话，
// 踢下线由 store 清理直接完成）。
func blockedUserGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		user := UserFromContext(c)
		if user == nil || user.GetID() == 0 {
			c.Next()
			return
		}
		if !IsAdminUserBlocked(c.Request.Context(), user.GetID()) {
			return
		}
		NewResponse(c, true).WithError(xerror.NewXCode(xcode.Unauthorized, "user is blocked"))
	}
}
