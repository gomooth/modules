package auth

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/modules/account/internal/helper"
	svc "server-api/modules/account/internal/service/admin/auth"
)

type Controller struct{}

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

	token, err := new(svc.Service).Login(ctx, &in,
		svc.WithClientIP(ctx.ClientIP()),
		svc.WithUserAgent(ctx.Request.UserAgent()),
		svc.WithReferer(ctx.Request.Referer()),
	)
	if err != nil {
		rru.WithError(err)
		return
	}

	rru.SetHeader(jwt.TokenHeaderKey, token.AccessToken)
	rru.Post(token)
}

func (c *Controller) Logout(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	err := new(svc.Service).Logout(ctx)
	rru.Delete(err)
}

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
