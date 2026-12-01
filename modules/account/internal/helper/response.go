package helper

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/restful"

	"server-api/shared/lang"
)

// NewResponse 创建响应处理器（模块薄壳：i18n 装配的共享权威在
// shared/lang，本函数仅保模块内 API 形态——既有调用方零改动）。
func NewResponse(ctx *gin.Context, i18n bool, opts ...restful.ResponseOption) restful.IResponse {
	return lang.NewResponse(ctx, i18n, opts...)
}
