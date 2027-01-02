package lang

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/pkg/http/restful"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
)

// NewResponse 创建响应处理器（i18n 响应装配的共享权威）：i18n 启用时
// 错误消息经 Handler 翻译（Accept-Language 生效、tag 归一命中词条键）。
// 跨模块消费方与 shared 层直接使用；模块内自有薄壳（先例
// modules/account/internal/helper，仅转发本函数）。
func NewResponse(ctx *gin.Context, i18n bool, opts ...restful.ResponseOption) restful.IResponse {
	if i18n {
		opts = append([]restful.ResponseOption{restful.WithResponseErrorMsgHandler(Handler())}, opts...)
	}

	return codelessHidingResponse{
		IResponse: restful.NewResponse(ctx, opts...),
		ctx:       ctx,
	}
}

// codelessHidingResponse 包装 restful.IResponse，对不带业务码且 HTTP 5xx 的
// XError 统一返回通用内部错误文案，原文与调用栈只进错误日志。
// 依赖包内部只有这几处会写错误消息（WithError/WithErrorData/Delete/Post/Put，
// 以及维持链式不绕过的 SetHeader），TableWithPagination/ListWithPagination 的
// 请求行解析失败不可达故不接管。
type codelessHidingResponse struct {
	restful.IResponse
	ctx *gin.Context
}

var _ restful.IResponse = codelessHidingResponse{}

// SetHeader 设置响应头（透传内层，不接管）。
func (r codelessHidingResponse) SetHeader(key, value string) restful.IResponse {
	r.IResponse.SetHeader(key, value)
	return r
}

// WithError 写错误响应（无业务码的 5xx 折通用内部错误文案）。
func (r codelessHidingResponse) WithError(err error) {
	r.IResponse.WithError(r.hideCodeless(err))
}

// WithErrorData 写错误+数据响应（错误侧同 WithError）。
func (r codelessHidingResponse) WithErrorData(err error, data any) {
	r.IResponse.WithErrorData(r.hideCodeless(err), data)
}

// Delete 写删除响应（错误侧同 WithError）。
func (r codelessHidingResponse) Delete(err error) {
	if err != nil {
		r.WithError(err)
		return
	}
	r.IResponse.Delete(nil)
}

// Post 写创建/更新响应（空实体按参数错误处理）。
func (r codelessHidingResponse) Post(entity any) {
	if entity == nil {
		r.WithError(xerror.New("post must has response entity"))
		return
	}
	r.IResponse.Post(entity)
}

// Put 写更新响应（空实体按参数错误处理）。
func (r codelessHidingResponse) Put(entity any) {
	if entity == nil {
		r.WithError(xerror.New("put must has response entity"))
		return
	}
	r.IResponse.Put(entity)
}

func (r codelessHidingResponse) hideCodeless(err error) error {
	if err == nil {
		return nil
	}

	var e xerror.XError
	if !errors.As(err, &e) || e.ErrorCode() != xcode.CodeNone || e.HttpStatus() < http.StatusInternalServerError {
		return err
	}

	const msg = "internal error without error code reached response layer"
	// 传 err.Error() 而非裸 err：xerror.LogValue 只取当前层 Message()，会丢失 Wrap 的底层原文
	if r.ctx != nil && r.ctx.Request != nil {
		slog.ErrorContext(r.ctx.Request.Context(), msg, "err", err.Error(), "stack", xerror.StackTrace(err))
	} else {
		slog.Error(msg, "err", err.Error(), "stack", xerror.StackTrace(err))
	}

	return xerror.NewXCode(xcode.InternalServerError)
}
