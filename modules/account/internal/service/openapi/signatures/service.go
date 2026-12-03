package signatures

import (
	"context"
	"strings"

	"github.com/gomooth/xerror"

	"server-api/modules/account/internal/cache"
	"server-api/modules/account/internal/ecode"
	"server-api/modules/account/internal/helper"
)

type Service struct{}

func (s *Service) Sign(ctx context.Context, h *helper.Header) (*helper.SignResult, error) {
	app, err := cache.NewOpenAPP().FirstByAppID(ctx, h.AppID)
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.BusinessError)
	}

	path := helper.GetRequestPath(ctx)
	qs, body := helper.ExtractRequestParams(ctx)
	result := helper.Sign(h.AppID, app.AppSecret, h.Timestamp, h.Nonce, path, qs, body)

	// 出口掩码：appSecret 与 signedText 内密钥段收尾 4 位可见——本端点
	// 挂轻链（仅验 AppID 与应用状态，不验签名），响应不得回吐完整密钥；
	// 自检方本地持有真值、经 signature 字段对拍。密钥恰在请求参数里重复
	// 出现时一并掩掉（对拍走 signature，展示串无害）。
	result.Global["appSecret"] = helper.MaskSecret(app.AppSecret)
	if len(app.AppSecret) > 0 {
		result.SignedText = strings.ReplaceAll(result.SignedText, app.AppSecret, result.Global["appSecret"])
	}

	result.Input = h.Sign
	result.Success = result.Input == result.Signature
	return result, nil
}
