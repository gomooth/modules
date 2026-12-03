package helper

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/xerror"

	"server-api/modules/account/internal/model"
)

var OpenAPPIDKey = "__open_app"

func ParseOpenAPP(ctx context.Context) (*model.OpenAPP, error) {
	gtx, ok := ctx.(*gin.Context)
	if !ok {
		return nil, xerror.New("to gtx failed")
	}

	v, ok := gtx.Get(OpenAPPIDKey)
	if !ok {
		return nil, nil
	}

	// comma-ok 防御：键值类型漂移（写侧改型）时返回 nil 而非 panic
	app, ok := v.(*model.OpenAPP)
	if !ok {
		return nil, nil
	}
	return app, nil
}
