package helper

import (
	"context"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/xerror"

	"server-api/modules/account/internal/ecode"
)

type Header struct {
	AppID      string `header:"App-Id" form:"appId"`
	AppVersion string `header:"Api-Version" form:"appVersion"`
	SignType   string `header:"Sign-Type" form:"signType"`
	Timestamp  string `header:"Timestamp" form:"timestamp"`
	// Nonce 请求随机数（一次性）：入签名规范串 + 验签后查重，防同签名请求
	// 在时间窗内原样重放。全签路径必填（缺失拒绝，专用码 11012）；轻链
	// （无签名端点）不使用——故 Validate 不校验本字段。
	Nonce string `header:"Nonce" form:"nonce"`
	Sign  string `header:"Sign" form:"sign"`
}

func (h *Header) Validate() error {
	if len(h.AppID) == 0 || len(h.AppVersion) == 0 || len(h.SignType) == 0 ||
		len(h.Timestamp) == 0 || len(h.Sign) == 0 {
		return xerror.NewXCode(ecode.MissRequired)
	}
	return h.validateCommon()
}

// ValidateWithoutSign 轻链校验（无签名端点）：不强制 Sign 头（该链不做
// 签名验证——强制 Sign 头是行为矛盾），其余头与版本/类型/时间戳口径同
// 全签校验。
func (h *Header) ValidateWithoutSign() error {
	if len(h.AppID) == 0 || len(h.AppVersion) == 0 || len(h.SignType) == 0 ||
		len(h.Timestamp) == 0 {
		return xerror.NewXCode(ecode.MissRequired)
	}
	return h.validateCommon()
}

func (h *Header) validateCommon() error {
	if h.AppVersion != Version {
		return xerror.NewXCode(ecode.RequiredParamError)
	}
	if h.SignType != "sha1" {
		return xerror.NewXCode(ecode.RequiredParamError)
	}
	if len(h.Timestamp) != 10 {
		return xerror.NewXCode(ecode.RequiredParamError)
	}
	if _, err := strconv.ParseInt(h.Timestamp, 10, 64); err != nil {
		return xerror.NewXCode(ecode.RequiredParamError)
	}
	return nil
}

func ParseHeader(ctx context.Context) (*Header, error) {
	gtx, ok := ctx.(*gin.Context)
	if !ok {
		return nil, xerror.New("parse gtx failed")
	}

	var h Header
	// 优先从 http header 解析
	if err := gtx.ShouldBindHeader(&h); nil != err {
		return nil, xerror.Wrap(err, "parse global header failed from http header")
	}

	//if h == nil {
	//	// 兼容：如果从 header 获取失败，则从 query 中获取
	//	if err := gtx.ShouldBindQuery(h); nil != err {
	//		return nil, xerror.Wrap(err, "parse global header failed from query string")
	//	}
	//}

	return &h, nil
}
