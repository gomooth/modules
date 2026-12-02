// Package times 系统时间能力包（开放面）：三方签名 timestamp 校准用。
package times

import (
	"context"
	"time"
)

// Service 系统时间服务。
type Service struct{}

// Current 服务器当前时间（本地时区）。
func (s *Service) Current(ctx context.Context) (*Entity, error) {
	now := time.Now()
	return &Entity{
		Zone:      now.In(time.Local).Location().String(),
		Time:      now.Format("2006-01-02 15:04:05.999"),
		Timestamp: now.UnixMilli(),
	}, nil
}
