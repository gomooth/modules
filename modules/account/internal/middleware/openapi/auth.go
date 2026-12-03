package openapi

import (
	"log/slog"
	"math"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/utils/valutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/cache"
	"server-api/modules/account/internal/ecode"
	"server-api/modules/account/internal/helper"
)

func Auth() gin.HandlerFunc {
	return auth(false)
}

func AuthWithoutSign() gin.HandlerFunc {
	return auth(true)
}

func auth(withoutSign bool) gin.HandlerFunc {
	// nonce 查重器挂载期构造（探全局 Redis：store 形态随实例固化）
	nonceGuard := newNonceGuard()

	return func(c *gin.Context) {
		// 错误出口走模块 helper（i18n：错误消息经 lang 词条翻译，Accept-Language 生效）
		rru := helper.NewResponse(c, true)

		h, err := helper.ParseHeader(c)
		if err != nil {
			rru.WithError(err)
			return
		}
		// 轻链（无签名端点）不强制 Sign 头；其余头口径同全签
		if withoutSign {
			if err := h.ValidateWithoutSign(); nil != err {
				rru.WithError(err)
				return
			}
		} else if err := h.Validate(); nil != err {
			rru.WithError(err)
			return
		}

		// 检查时间是否超过 5分钟
		if !withoutSign {
			// nonce 必填（专用码——消费方可区分「缺 nonce」与「签名错」；
			// 拒绝先于时间窗与验签）
			if len(h.Nonce) == 0 {
				rru.WithError(xerror.NewXCode(ecode.NonceMissing))
				return
			}

			requestAt := time.Unix(int64(valutil.Int(h.Timestamp)), 0)
			if math.Abs(time.Now().Sub(requestAt).Minutes()) > 5 {
				rru.WithError(xerror.NewXCode(ecode.RequestExpired))
				return
			}
		}

		// 获取应用
		app, err := cache.NewOpenAPP().FirstByAppID(c, h.AppID)
		if err != nil {
			if xerror.IsXCode(err, xcode.DBRecordNotFound) {
				rru.WithError(xerror.NewXCode(ecode.OpenAPIClosed))
				return
			}

			rru.WithError(xerror.WrapWithXCode(err, ecode.InternalError))
			return
		}
		if app.State != attr.OpenAPPStateNormal {
			rru.WithError(xerror.NewXCode(ecode.OpenAPIClosed))
			return
		}

		// 写入自定义上下文
		c.Set(helper.OpenAPPIDKey, app)

		if withoutSign {
			c.Next()
			return
		}

		// 检查签名
		qs, body := helper.ExtractRequestParams(c)
		path := c.Request.URL.Path
		sign := helper.Sign(h.AppID, app.AppSecret, h.Timestamp, h.Nonce, path, qs, body)
		if h.Sign != sign.Signature {
			if !global.Env().IsProd() {
				slog.DebugContext(c.Request.Context(), "sign failed", "timestamp", h.Timestamp, "input", h.Sign, "sign", sign.Signature)
			}
			rru.WithError(xerror.NewXCode(ecode.SignError))
			return
		}

		// nonce 查重（验签通过之后：前置会让无凭证方刷写 nonce 键空间）——
		// 同一签名请求在时间窗内原样重放，此处拒绝
		if !nonceGuard.seen(c.Request.Context(), h.AppID, h.Nonce) {
			rru.WithError(xerror.NewXCode(ecode.NonceReused))
			return
		}

		c.Next()
	}
}
