package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestNormalizeAPIPoint API 权限点归一键：目录隔离与域名隔离两种注册形态的
// 同一业务路由归一为同一键（方法 + 单空格 + 去端口段路径）。
func TestNormalizeAPIPoint(t *testing.T) {
	assert.Equal(t, "GET /rbac/roles", NormalizeAPIPoint("GET", "/admin/rbac/roles"), "目录形态剥离端口段")
	assert.Equal(t, "GET /rbac/roles", NormalizeAPIPoint("GET", "/rbac/roles"), "域名形态原样")
	assert.Equal(t, "POST /rbac/roles/:id", NormalizeAPIPoint("POST", "/admin/rbac/roles/:id"), "含入参段路径仅剥端口段")
	assert.Equal(t, "PUT /system/time", NormalizeAPIPoint("PUT", "/system/time"), "无端口段路径原样保留")
	assert.NotEqual(t, NormalizeAPIPoint("GET", "/rbac/roles"), NormalizeAPIPoint("POST", "/admin/rbac/roles"), "方法不同键不同")
}
