package helper

import (
	"context"
	"log/slog"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
)

// ParseUser 从上下文中解析授权用户
func ParseUser(ctx context.Context) (*httpcontext.User, error) {
	htx, err := httpcontext.Parse(ctx)
	if nil != err {
		return nil, err
	}

	return htx.User(), nil
}

// UserFromContext 从上下文中获取授权用户，解析失败返回零值
func UserFromContext(ctx context.Context) *httpcontext.User {
	user, err := ParseUser(ctx)
	if nil != err {
		slog.WarnContext(ctx, "UserFromContext: parse failed", "err", err)
		return &httpcontext.User{}
	}

	return user
}

// ParseAdminAccessUser 独立解析管理端 Bearer access token（OIDC 公开回调接口
// 无 guard 链可用的独立入口——不走、也不改 guard 中间件链）：签名+过期+
// refresh 拒收经 ParseJWTUser（pkg 对 typ=refresh 的访问解析直接拒绝，无需另行
// 判型）；面绑定校验照 guard.go faceGuard 语义；stateful 形态补 AdminStatefulStore()
// .Check（照 statefulAdminGuard 的 JWTStatefulWith 校验语义；一次一验、不做
// 滑动续期——回调为单发请求，会话空闲窗口由 guard 链流量顺延）。任一步失败
// 返回 error，调用方折 401。
func ParseAdminAccessUser(ctx *gin.Context) (*httpcontext.User, error) {
	user, err := jwt.ParseJWTUser(ctx, JWTOption())
	if err != nil {
		return nil, err
	}
	if user == nil || user.GetID() == 0 || user.Extend["face"] != "admin" {
		return nil, xerror.NewXCode(xcode.Unauthorized, "token face mismatch")
	}

	if SessionMode() == SessionModeStateful {
		store, err := AdminStatefulStore()
		if err != nil {
			return nil, err
		}
		if err := store.Check(ctx.Request.Context(), user.ID, jwt.AuthorizationToken(ctx)); err != nil {
			return nil, xerror.WrapWithXCode(err, xcode.Unauthorized)
		}
	}

	return user, nil
}
