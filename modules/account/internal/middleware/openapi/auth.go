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
	return func(c *gin.Context) {
		// 错误出口走模块 helper（i18n：错误消息经 lang 词条翻译，X-Language 生效）
		rru := helper.NewResponse(c, true)

		h, err := helper.ParseHeader(c)
		if err != nil {
			rru.WithError(err)
			return
		}
		if err := h.Validate(); nil != err {
			rru.WithError(err)
			return
		}

		// 检查时间是否超过 5分钟
		if !withoutSign {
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
		sign := helper.Sign(h.AppID, app.AppSecret, h.Timestamp, path, qs, body)
		if h.Sign != sign.Signature {
			if !global.Env().IsProd() {
				slog.DebugContext(c.Request.Context(), "sign failed", "timestamp", h.Timestamp, "input", h.Sign, "sign", sign.Signature)
			}
			rru.WithError(xerror.NewXCode(ecode.SignError))
			return
		}

		c.Next()
	}
}
