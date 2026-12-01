package system

import (
	"context"
	"time"

	"github.com/gomooth/xerror"

	"server-api/modules/account/internal/cache"
	"server-api/modules/account/internal/ecode"
	"server-api/modules/account/internal/helper"
)

type Service struct{}

func (s *Service) CurrentTime(ctx context.Context) (*CurrentTimeEntity, error) {
	now := time.Now()
	return &CurrentTimeEntity{
		Zone:      now.In(time.Local).Location().String(),
		Time:      now.Format("2006-01-02 15:04:05.999"),
		Timestamp: now.UnixMilli(),
	}, nil
}

func (s *Service) Sign(ctx context.Context, h *helper.Header) (*helper.SignResult, error) {
	app, err := cache.NewOpenAPP().FirstByAppID(ctx, h.AppID)
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.BusinessError)
	}

	path := helper.GetRequestPath(ctx)
	qs, body := helper.ExtractRequestParams(ctx)
	result := helper.Sign(h.AppID, app.AppSecret, h.Timestamp, path, qs, body)
	result.Input = h.Sign
	result.Success = result.Input == result.Signature
	return result, nil
}
