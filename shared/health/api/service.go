package api

import (
	healthsvc "server-api/shared/health"
)

// Service 健康检查服务（薄代理，实际逻辑在 domain/health 包）
type Service = healthsvc.Service
