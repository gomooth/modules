package auth

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/modules/account/internal/helper"
	svc "server-api/modules/account/internal/service/admin/auth"
)

// Controller 管理端认证域控制器（登录/登出/改密/刷新凭证）。
type Controller struct{}

// Token 登录签发访问凭证（公开端点：账密换 token）。
func (c *Controller) Token(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	var in svc.CreateTokenRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	if err := in.Validate(); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}

	token, err := new(svc.Service).Login(ctx.Request.Context(), &in,
		svc.WithClientIP(ctx.ClientIP()),
		svc.WithUserAgent(ctx.Request.UserAgent()),
		svc.WithReferer(ctx.Request.Referer()),
		svc.WithUTMHeader(ctx.Request.Header),
	)
	if err != nil {
		rru.WithError(err)
		return
	}

	// token 经响应 body 返回（accessToken 字段，OAuth token 端点惯例）；
	// 响应侧不占用请求头语义的 Authorization（RFC 9110）
	rru.Post(token)
}

// Logout 注销当前登录用户的管理端会话。
func (c *Controller) Logout(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	err := new(svc.Service).Logout(ctx)
	rru.Delete(err)
}

// ChangePwd 修改当前登录用户密码。
func (c *Controller) ChangePwd(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	var in svc.ChangePwdRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	if err := in.Validate(); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}

	if err := new(svc.Service).ChangePwd(ctx, &in); nil != err {
		rru.WithError(err)
		return
	}

	rru.WithMessage("success")
}

// RefreshToken 刷新访问凭证（公开端点：凭 refresh token 本身认证）
func (c *Controller) RefreshToken(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	var in svc.CreateTokenRefreshRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}
	if err := in.Validate(); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}

	entity, err := new(svc.Service).RefreshToken(ctx.Request.Context(), &in)
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Post(entity)
}
