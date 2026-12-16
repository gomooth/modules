package testhelper

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 子进程端到端测试基建：构建主服务二进制、以独立配置起子进程、探活收退出码。
// 供进程生命周期类用例使用；调用方用例头自行判 testing.Short() 决定是否跳过
// （本文件不判——gate 单测档与全量档的分档归用例）。

// FreePort 探测一个空闲高位端口（Listen :0 取端口后释放；存在被并发抢用的
// 微竞态，端到端场景接受）。
func FreePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("探测空闲端口失败: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// BuildServer 构建主服务二进制，产物路径落当前用例的临时目录（随用例清理；
// go build 增量缓存使重复调用近乎瞬时，无需跨用例共享产物）。
func BuildServer(t *testing.T) string {
	t.Helper()
	root, err := FindProjectRoot()
	if err != nil {
		t.Fatalf("定位项目根失败: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "server-main")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/server")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("构建服务二进制失败: %v\n%s", err, out)
	}
	return bin
}

// SpawnedServer 子进程服务句柄：进程命令、日志文件路径与退出态。
type SpawnedServer struct {
	Cmd     *exec.Cmd
	LogPath string

	waitDone chan struct{}
	exitCode int
}

// SpawnServer 以指定配置起子进程服务：cwd 为独立临时目录（storage/logs 等
// 相对路径落点全部隔离，不污染项目根），stdout/stderr 合流落 server.log。
// 进程退出态由内部 goroutine 统一收取（Wait 单次语义），供 WaitReady/WaitExit
// 与用例收尾兜底共用。
func SpawnServer(t *testing.T, confPath string, extraArgs ...string) *SpawnedServer {
	t.Helper()
	bin := BuildServer(t)
	dir := t.TempDir()
	logPath := filepath.Join(dir, "server.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("创建子进程日志文件失败: %v", err)
	}

	args := append([]string{"-conf=" + confPath}, extraArgs...)
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动子进程失败: %v", err)
	}

	s := &SpawnedServer{Cmd: cmd, LogPath: logPath, waitDone: make(chan struct{})}
	go func() {
		defer close(s.waitDone)
		defer logFile.Close()
		s.exitCode = exitCodeOf(cmd.Wait())
	}()
	t.Cleanup(func() {
		select {
		case <-s.waitDone:
		default:
			// 用例收尾进程仍活（漏等场景）：兜底击杀并等待退出态落定
			_ = cmd.Process.Kill()
			<-s.waitDone
		}
	})
	return s
}

// WaitReady 轮询探针 URL 至 200；进程提前退出或超时均 fail（附日志尾部）。
func (s *SpawnedServer) WaitReady(t *testing.T, probeURL string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	for time.Now().Before(deadline) {
		select {
		case <-s.waitDone:
			t.Fatalf("子进程在就绪前退出（退出码 %d）——日志尾部:\n%s", s.exitCode, s.LogTail(t))
		default:
		}
		resp, err := client.Get(probeURL)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("就绪探针超时（%v, %s）——日志尾部:\n%s", timeout, probeURL, s.LogTail(t))
}

// WaitExit 等待子进程退出并返回退出码；超时击杀进程并 fail。
func (s *SpawnedServer) WaitExit(t *testing.T, timeout time.Duration) int {
	t.Helper()
	select {
	case <-s.waitDone:
		return s.exitCode
	case <-time.After(timeout):
		_ = s.Cmd.Process.Kill()
		t.Fatalf("子进程未在 %v 内退出——日志尾部:\n%s", timeout, s.LogTail(t))
	}
	return -1
}

// LogContains 判断子进程日志是否包含子串。
func (s *SpawnedServer) LogContains(t *testing.T, substr string) bool {
	t.Helper()
	data, err := os.ReadFile(s.LogPath)
	if err != nil {
		t.Fatalf("读子进程日志失败: %v", err)
	}
	return bytes.Contains(data, []byte(substr))
}

// LogTail 返回日志尾部（失败诊断与留痕用）。
func (s *SpawnedServer) LogTail(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(s.LogPath)
	if err != nil {
		return fmt.Sprintf("(读日志失败: %v)", err)
	}
	const tail = 2000
	if len(data) > tail {
		data = data[len(data)-tail:]
	}
	return string(data)
}

// exitCodeOf 从 exec.Wait 的返回错误提取进程退出码（正常退出=0；非 ExitError
// 形态的异常返回 -1）。
func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// RenderMinimalConfig 渲染最小可运行子进程配置（sqlite 开箱、redis 关闭、
// 指定监听端口），落临时目录并返回配置路径。子进程专用；进程内集成测试
// 请走 SetupTest 系列（会读真实测试配置）。
func RenderMinimalConfig(t *testing.T, port int) string {
	t.Helper()
	dir := t.TempDir()
	confPath := filepath.Join(dir, "config.toml")
	content := fmt.Sprintf(minimalConfigTemplate, port, filepath.Join(dir, "platform.db"))
	if err := os.WriteFile(confPath, []byte(content), 0o644); err != nil {
		t.Fatalf("写最小配置失败: %v", err)
	}
	return confPath
}

// AppendConfig 在已渲染的配置文件末尾追加配置片段（子进程端到端用例按需
// 加段）；confPath 须已存在。
func AppendConfig(t *testing.T, confPath, extra string) {
	t.Helper()
	f, err := os.OpenFile(confPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("打开配置文件失败: %v", err)
	}
	defer f.Close()
	if _, err := f.WriteString("\n" + extra + "\n"); err != nil {
		t.Fatalf("追加配置失败: %v", err)
	}
}

// RewriteConfig 把配置文件里的锚文本替换为新文本后写回。锚须恰好出现一次
// （零次=模板改了形态、多次=替换面不唯一），否则用例失败——静默的零替换
// 会让后续断言在未改动的配置上跑出假绿。
func RewriteConfig(t *testing.T, confPath, from, to string) {
	t.Helper()
	raw, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatalf("读配置文件失败: %v", err)
	}
	if n := bytes.Count(raw, []byte(from)); n != 1 {
		t.Fatalf("替换锚 %q 应恰好出现一次，实际 %d 次: %s", from, n, confPath)
	}
	if err := os.WriteFile(confPath, []byte(strings.ReplaceAll(string(raw), from, to)), 0o644); err != nil {
		t.Fatalf("写配置文件失败: %v", err)
	}
}

// AppLog 返回子进程应用日志全文（storage/logs/<category>/ 下按天一个
// 日志文件，全部拼接）。没有日志文件即用例失败——先确认日志存在，后续
// 「含某条」断言的失败才不会被误读成缺那一条。
func (s *SpawnedServer) AppLog(t *testing.T, category string) string {
	t.Helper()
	dir := filepath.Join(s.Cmd.Dir, "storage", "logs", category)
	files, err := filepath.Glob(filepath.Join(dir, "*.log"))
	if err != nil {
		t.Fatalf("匹配应用日志文件失败: %v", err)
	}
	if len(files) == 0 {
		t.Fatalf("子进程应用日志目录下没有日志文件: %s", dir)
	}
	var sb strings.Builder
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("读应用日志失败: %v", err)
		}
		sb.Write(data)
	}
	return sb.String()
}

const minimalConfigTemplate = `[app]
id = "lifecycle-test"
name = "生命周期测试"
env = "test"
secret = "go-quick-server-template"
    [app.log]
    level = "info"
    std_print = true

[server]
shutdown_timeout = 60
    [server.user]
    addr = "127.0.0.1:%d"
    host = ""

[data]
    [data.persistent]
    enabled = true
    auto_migrate = true
        [[data.persistent.connects]]
        name = "platform"
        type = "sqlite"
        dsn = %q
        max_open = 10
    [data.redis]
    enabled = false
`
