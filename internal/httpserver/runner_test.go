package httpserver

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/registry"
	"server-api/testhelper"
)

// TestStartOccupiedAddrFails 端口占用应同步报错：绑定失败属于启动期错误，
// Start 必须当场返回（异步绑定形态会延到 ReportStartError 路径、调用方
// 拿到 nil 以为已起）。
func TestStartOccupiedAddrFails(t *testing.T) {
	require.NoError(t, testhelper.SetupTest())
	t.Cleanup(registry.ResetForTest)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	addr := ln.Addr().String()

	r := NewRunner("occupy-test", registry.PortUser, addr, nil, 0)
	err = r.Start()
	assert.Error(t, err, "地址被占用时 Start 应同步返回错误")

	// 占用失败路径不产生待关停资源；Shutdown 幂等防悬挂（server 未建）
	assert.NoError(t, r.Shutdown())
}
