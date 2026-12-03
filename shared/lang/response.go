package lang

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/restful"
)

// NewResponse 创建响应处理器（i18n 响应装配的共享权威）：i18n 启用时
// 错误消息经 Handler 翻译（Accept-Language 生效、tag 归一命中词条键）。
// 跨模块消费方与 shared 层直接使用；模块内自有薄壳（先例
// modules/account/internal/helper，仅转发本函数）。
func NewResponse(ctx *gin.Context, i18n bool, opts ...restful.ResponseOption) restful.IResponse {
	if i18n {
		opts = append([]restful.ResponseOption{restful.WithResponseErrorMsgHandler(Handler())}, opts...)
	}

	return restful.NewResponse(ctx, opts...)
}
