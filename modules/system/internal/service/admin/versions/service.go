// Package versions 版本信息能力包（管理端）：构建参数（ldflags 注入）与
// 运行环境回显。构建参数给什么回什么（零值即空串）——运行期的 "unknown"
// 来自 cmd/server 包级 ldflags 变量缺省注入；注入是部署管线责任，接口不隐藏不猜测。
package versions

import (
	"context"

	"server-api/internal/config"
	"server-api/internal/global"
)

// Service 版本信息服务。
type Service struct{}

// Current 当前构建版本信息（版本/构建时间/提交哈希/运行环境）。
func (s *Service) Current(ctx context.Context) (*Entity, error) {
	bp := global.BuildParam
	return &Entity{
		Version:   bp.Version,
		BuildTime: bp.BuildTime,
		GitCommit: bp.GitCommit,
		Env:       config.Current().App.Env,
	}, nil
}
