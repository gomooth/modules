package helper

import (
	"context"
	"log/slog"

	"github.com/gomooth/pkg/http/httpcontext"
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
