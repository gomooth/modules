package main

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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

	srv.WaitReady(t, fmt.Sprintf("http://127.0.0.1:%d/readyz", port), 45*time.Second)
	t.Logf("子进程日志留痕: %s", srv.LogPath)

	if err := srv.Cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("发送 SIGTERM 失败: %v", err)
	}
	// 退出码等待用事件等待（进程退出即返回），上限只作兜底：上限须盖过子进程
	// 自身完整的优雅关停内部预算（端口关停 + 生产者关闭 + 设施释放，最坏约
	// 60 秒）——全量负载下关停变慢属正常，固定小上限会把「慢而优雅」误杀成红
	code := srv.WaitExit(t, 90*time.Second)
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
	k := bytes.Index(data, []byte(`msg="mq producer shutdown"`))
	r := bytes.Index(data, []byte("platform resources released"))
	if j < 0 || k < 0 || r < 0 || j >= k || k >= r {
		t.Fatalf("关闭链日志顺序断言失败（应为 Server exiting → mq producer shutdown → platform resources released）——日志尾部:\n%s", srv.LogTail(t))
	}
	if srv.LogContains(t, "mq producer shutdown failed") {
		t.Fatalf("生产者关闭不应报错——日志尾部:\n%s", srv.LogTail(t))
	}
}

// TestServerLifecycleStartFailure 端口绑定失败必须非零退出码（部署可用性：
// systemd/k8s 崩溃探测依赖退出码）。端口运行器同步绑定：绑定失败属启动期
// 错误，经 app 管理器启动失败路径 fail loud——日志应记录端口监听失败并
// 以非零码退出（历史形态为异步上报+退出码丢失，已由同步绑定根除）。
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
	defer func() { _ = l.Close() }()

	conf := testhelper.RenderMinimalConfig(t, port)
	srv := testhelper.SpawnServer(t, conf, "-mode=user")
	code := srv.WaitExit(t, 30*time.Second)
	if code == 0 {
		t.Fatalf("端口绑定失败应以非零退出码退出，日志尾部:\n%s", srv.LogTail(t))
	}
	if !srv.LogContains(t, "user-port listen") {
		t.Fatalf("失败日志应含端口监听失败的启动期记录——日志尾部:\n%s", srv.LogTail(t))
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

// TestServerLifecycleConfigWarningsInAppLog 配置告警（未识别键、段名无对应
// 模块、环境标识未识别）须进应用日志：配置解析先于日志初始化，解析期直接
// 输出只到标准错误流——只采集文件日志的部署看不到告警。用例关闭控制台
// 镜像（模拟只采集文件日志的部署），断言告警在应用日志里、不在标准错误流
// 里；只告警不报错——服务照常就绪、优雅关闭退出码 0。
func TestServerLifecycleConfigWarningsInAppLog(t *testing.T) {
	if testing.Short() {
		t.Skip("全量档专用（子进程端到端）")
	}
	port := testhelper.FreePort(t)
	conf := testhelper.RenderMinimalConfig(t, port)
	testhelper.RewriteConfig(t, conf, `std_print = true`, `std_print = false`)
	// 环境标识拼错即按生产形态处理，出厂密钥会被拦截——换成非出厂值
	testhelper.RewriteConfig(t, conf, `secret = "go-quick-server-template"`, `secret = "lifecycle-test-secret"`)
	testhelper.RewriteConfig(t, conf, `env = "test"`, `env = "devn"`)
	testhelper.AppendConfig(t, conf, "[server.admin.rate_limt]\nip_per_minute = 1\n\n[modules.no-such-module]\nstrict = true\n")
	srv := testhelper.SpawnServer(t, conf, "-mode=user")

	probe := fmt.Sprintf("http://127.0.0.1:%d/readyz", port)
	srv.WaitReady(t, probe, 45*time.Second)
	t.Logf("子进程日志留痕: %s", srv.LogPath)

	// 环境标识拼错按生产形态处理：名单外 origin 不回写 ACAO
	req, err := http.NewRequest(http.MethodGet, probe, nil)
	if err != nil {
		t.Fatalf("构造探针请求失败: %v", err)
	}
	req.Header.Set("Origin", "https://evil.example.com")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("带 Origin 的探针请求失败: %v", err)
	}
	_ = resp.Body.Close()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("环境标识拼错应按生产形态处理（名单外 origin 不回写 ACAO），实际 ACAO=%q", got)
	}

	if err := srv.Cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("发送 SIGTERM 失败: %v", err)
	}
	// 同上：事件等待 + 兜底上限盖过子进程完整关停预算，负载下慢关停不误杀
	if code := srv.WaitExit(t, 90*time.Second); code != 0 {
		t.Fatalf("外部信号优雅关闭后退出码应为 0，实际 %d——日志尾部:\n%s", code, srv.LogTail(t))
	}

	appLog := srv.AppLog(t, "user")
	for _, want := range []string{
		"config contains unrecognized keys (ignored)",
		"server.admin.rate_limt.ip_per_minute",
		"no-such-module",
		"is not a recognized value, treated as production",
	} {
		if !strings.Contains(appLog, want) {
			t.Errorf("应用日志应含配置告警 %q——应用日志:\n%s", want, appLog)
		}
	}
	for _, absent := range []string{
		"config contains unrecognized keys",
		"is not a recognized value",
	} {
		if srv.LogContains(t, absent) {
			t.Errorf("配置告警 %q 不应再走标准错误流——子进程日志尾部:\n%s", absent, srv.LogTail(t))
		}
	}
}

// TestServerLifecycleModeHelpListsWorker `-h` 帮助文本的 `-mode` 须列出全部运行
// 形态（含 worker）：-mode 是运行形态的唯一入口，部署编排据此传参，帮助里
// 缺的形态等于部署者无从得知可用值。
func TestServerLifecycleModeHelpListsWorker(t *testing.T) {
	if testing.Short() {
		t.Skip("全量档专用（子进程端到端）")
	}
	// -h 在配置解析之前退出，配置路径不会被读取
	srv := testhelper.SpawnServer(t, filepath.Join(t.TempDir(), "unused.toml"), "-h")
	if code := srv.WaitExit(t, 15*time.Second); code != 0 {
		t.Fatalf("-h 应以退出码 0 结束，实际 %d——日志尾部:\n%s", code, srv.LogTail(t))
	}
	if !srv.LogContains(t, "all, user, admin, openapi, cronjob/cron/job, consumer, worker, cmd/command") {
		t.Fatalf("-mode 帮助文本应列出全部运行形态（含 worker）——日志尾部:\n%s", srv.LogTail(t))
	}
}

// TestServerLifecycleWorkerModeAccepted `-mode=worker` 必须通过形态分发：以不
// 存在的配置文件启动，进程应越过形态分发、失败在后续启动阶段（退出码 1），
// 而不是报「mode err」退出——不依赖定时/消费基础设施即可验证形态被接受。
func TestServerLifecycleWorkerModeAccepted(t *testing.T) {
	if testing.Short() {
		t.Skip("全量档专用（子进程端到端）")
	}
	noSuch := filepath.Join(t.TempDir(), "no-such.toml")
	srv := testhelper.SpawnServer(t, noSuch, "-mode=worker")
	code := srv.WaitExit(t, 15*time.Second)
	if code != 1 {
		t.Fatalf("坏配置应经 log.Fatalf 以退出码 1 终止，实际 %d——日志尾部:\n%s", code, srv.LogTail(t))
	}
	if srv.LogContains(t, "mode err") {
		t.Fatalf("-mode=worker 应被接受，不应报形态错误——日志尾部:\n%s", srv.LogTail(t))
	}
}
