package openapi

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestGuardChainShape 组合单点链形态：Guard/GuardWithoutSign 均为
// SignDebug + 对应 Auth 件的两节链（结构断言；行为级由 system 域
// 挂载测试与 guard_flow 兜底——spec D1「组合原样上收」）。
func TestGuardChainShape(t *testing.T) {
	assert.Len(t, Guard(), 2, "Guard() 应为 SignDebug+Auth 两节链")
	assert.Len(t, GuardWithoutSign(), 2, "GuardWithoutSign() 应为 SignDebug+AuthWithoutSign 两节链")
}
