package main

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"server-api/testhelper"
)

// 进程生命周期端到端：真二进制、真信号、真退出码。全量档专用（短档跳过——
// 单测档零设施不构建子进程）。探针路径 /readyz：健康探针挂载在端口引擎根
// （facepath 前缀只属于模块面路由）。

// TestServerLifecycleGracefulShutdown 正常起服 → SIGTERM → 优雅关闭：
// 退出码 0，关闭链日志按序出现（Server shutting down → Server exiting）。
func TestServerLifecycleGracefulShutdown(t *testing.T) {
	if testing.Short() {
		t.Skip("全量档专用（子进程端到端）")
	}
	port := testhelper.FreePort(t)
	conf := testhelper.RenderMinimalConfig(t, port)
	srv := testhelper.SpawnServer(t, conf, "-mode=user")

	srv.WaitReady(t, fmt.Sprintf("http://127.0.0.1:%d/readyz", port), 20*time.Second)
	t.Logf("子进程日志留痕: %s", srv.LogPath)

	if err := srv.Cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("发送 SIGTERM 失败: %v", err)
	}
	code := srv.WaitExit(t, 20*time.Second)
	if code != 0 {
		t.Fatalf("外部信号优雅关闭后退出码应为 0，实际 %d——日志尾部:\n%s", code, srv.LogTail(t))
	}

	data, err := os.ReadFile(srv.LogPath)
	if err != nil {
		t.Fatalf("读子进程日志失败: %v", err)
	}
	i := bytes.Index(data, []byte("Server shutting down"))
	j := bytes.Index(data, []byte("Server exiting"))
	if i < 0 || j < 0 || i > j {
		t.Fatalf("关闭链日志顺序断言失败（shutting down 应先于 exiting）——日志尾部:\n%s", srv.LogTail(t))
	}
	if !srv.LogContains(t, "platform resources released") {
		t.Fatalf("平台释放完成日志应出现——日志尾部:\n%s", srv.LogTail(t))
	}
}

// TestServerLifecycleStartFailure 端口绑定失败必须非零退出码（部署可用性：
// systemd/k8s 崩溃探测依赖退出码）。当前已知缺陷形态：绑定失败经运行器上报
// 触发优雅关闭后静默退出码 0——本用例为该行为的守护（修复后退出码应恒非 0）。
func TestServerLifecycleStartFailure(t *testing.T) {
	if testing.Short() {
		t.Skip("全量档专用（子进程端到端）")
	}
	port := testhelper.FreePort(t)
	// 占住目标端口制造绑定冲突（保持监听不关）
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatalf("占位监听失败: %v", err)
	}
	defer l.Close()

	conf := testhelper.RenderMinimalConfig(t, port)
	srv := testhelper.SpawnServer(t, conf, "-mode=user")
	code := srv.WaitExit(t, 30*time.Second)
	if code == 0 {
		t.Fatalf("端口绑定失败应以非零退出码退出（当前为 0——故障经优雅关闭后退出码丢失），日志尾部:\n%s", srv.LogTail(t))
	}
	if !srv.LogContains(t, "runtime error") {
		t.Fatalf("失败日志应含端口运行期错误记录——日志尾部:\n%s", srv.LogTail(t))
	}
}

// TestServerLifecycleBadConfig 配置文件不存在：初始化失败 fail loud
// （log.Fatalf 路径，退出码 1）。
func TestServerLifecycleBadConfig(t *testing.T) {
	if testing.Short() {
		t.Skip("全量档专用（子进程端到端）")
	}
	noSuch := filepath.Join(t.TempDir(), "no-such.toml")
	srv := testhelper.SpawnServer(t, noSuch, "-mode=user")
	code := srv.WaitExit(t, 15*time.Second)
	if code != 1 {
		t.Fatalf("坏配置应经 log.Fatalf 以退出码 1 终止，实际 %d——日志尾部:\n%s", code, srv.LogTail(t))
	}
}
