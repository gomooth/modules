package testhelper

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

// buildLockTimeout 稳定产物目录锁的自旋等待上限。包级变量便于单测缩短超时
// 做降级路径用例。
var buildLockTimeout = 10 * time.Minute

// 稳定产物构建态：buildMu 串行化进程内并发调用（并行用例同抢稳定路径只付
// 一次构建 + 排队 copy）；stableBuilt 标记本进程已构建过（进程内只构建一次
// 语义）；buildInvocations 记录本进程实际发起 go build 的次数（单测观测
// 「第二次未调 go build」用；降级路径不持 buildMu，故用原子量）。
var (
	buildMu          sync.Mutex
	stableBuilt      bool
	buildInvocations atomic.Int32
)

// BuildServer 构建主服务二进制，返回当前用例可 exec 的副本路径。
//
// 产物先落跨用例共享的稳定路径（进程内只构建一次，后续调用只付一次 copy，
// 免去重复链接大二进制），再 copy 一份到用例临时目录返回——exec 的永远是
// 副本：稳定产物不被运行中的子进程占用，另一进程覆盖它不触发 ETXTBSY。
// 跨进程经 <稳定路径>.lock 目录锁互斥；锁被活进程长期占住则自旋到超时降级
// 为独立构建，不阻塞测试。是否需要重链由 Go 的 buildid 比对决定，本函数
// 不做「文件存在就跳过」的 stat 判断——那只会在源码改动后复用旧二进制。
func BuildServer(t *testing.T) string {
	t.Helper()
	root, err := FindProjectRoot()
	if err != nil {
		t.Fatalf("定位项目根失败: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "server-main")
	stable := stableServerArtifactPath(root)
	if err := os.MkdirAll(filepath.Dir(stable), 0o755); err != nil {
		t.Fatalf("创建稳定产物目录失败: %v", err)
	}

	if !acquireBuildLock(stable + ".lock") {
		// 锁等待超时/获取失败：降级独立构建（提示已在 acquire 内输出）
		buildServerBinary(t, root, bin)
		return bin
	}
	defer func() { _ = os.RemoveAll(stable + ".lock") }() // 目录锁：移除即释放（锁内有 pid 文件，须 RemoveAll）

	buildMu.Lock()
	defer buildMu.Unlock()
	// 进程内首次必走 go build（命中与否由 buildid 决定，跨进程也由此保证
	// 源码新鲜度）；此后仅当稳定产物被外部清理时 stat 自愈重建
	if _, err := os.Stat(stable); !stableBuilt || err != nil {
		buildServerBinary(t, root, stable)
	}
	stableBuilt = true
	copyExecutable(t, stable, bin)
	return bin
}

// stableServerArtifactPath 稳定产物路径：
// os.TempDir()/qst-testserver-<uid>-<hex(sha256(root+"\x00"+modulePath)[:6])>/server-main
// 哈希输入 = 项目根绝对路径 + 模块路径：区分 worktree 与仓；目录名带 uid：
// Linux 共享 /tmp 下不同用户不互等锁。
func stableServerArtifactPath(root string) string {
	sum := sha256.Sum256([]byte(root + "\x00" + modulePath()))
	return filepath.Join(os.TempDir(),
		fmt.Sprintf("qst-testserver-%d-", os.Getuid())+hex.EncodeToString(sum[:6]),
		"server-main")
}

// staleCleanMaxFails 自愈分支残留目录清理的连续失败容忍次数：达到即视为环境
// 异常（权限/占用类），停止自旋走降级——不无退避地空转到锁超时。
const staleCleanMaxFails = 3

// acquireBuildLock 抢占稳定产物的目录锁（os.Mkdir 原子性），持锁者把本进程
// pid 写进锁内 pid 文件。EEXIST 时读 pid：持有进程已死则先以目录 rename 原子
// 认领残留（并发自愈只有一个成功者，互不拆锁），清掉认领目录后重抢；认领
// 失败=他人已认领，退回自旋。持有进程存活则 50ms 自旋，超 buildLockTimeout
// 放弃并输出一行 stderr 提示（调用方降级独立构建）。非竞争性错误（权限等）
// 同样放弃走降级，不阻塞测试。
func acquireBuildLock(lockDir string) bool {
	deadline := time.Now().Add(buildLockTimeout)
	staleCleanFails := 0
	for {
		err := os.Mkdir(lockDir, 0o755)
		if err == nil {
			_ = os.WriteFile(filepath.Join(lockDir, "pid"), []byte(strconv.Itoa(os.Getpid())), 0o644)
			return true
		}
		if !os.IsExist(err) {
			fmt.Fprintf(os.Stderr, "testhelper: 稳定产物锁不可用（%v），降级独立构建: %s\n", err, lockDir)
			return false
		}
		if lockHolderAlive(lockDir) {
			if time.Now().After(deadline) {
				fmt.Fprintf(os.Stderr, "testhelper: 稳定产物锁等待超时（%v），降级独立构建: %s\n", buildLockTimeout, lockDir)
				return false
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		// 持有进程已死：rename 原子认领残留——目标带本进程 pid，并发认领者
		// 只有一个成功，其余退回自旋等对方建新锁（成功者随后清认领目录）
		stale := lockDir + ".stale." + strconv.Itoa(os.Getpid())
		if err := os.Rename(lockDir, stale); err != nil {
			if time.Now().After(deadline) {
				fmt.Fprintf(os.Stderr, "testhelper: 稳定产物锁等待超时（%v），降级独立构建: %s\n", buildLockTimeout, lockDir)
				return false
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if err := os.RemoveAll(stale); err != nil {
			// 认领目录清理持续失败：停止自旋降级独立构建（残留目录留给
			// 系统临时目录清理，不再消耗 CPU 空转）
			staleCleanFails++
			if staleCleanFails >= staleCleanMaxFails {
				fmt.Fprintf(os.Stderr, "testhelper: 残留锁清理连续失败 %d 次（%v），降级独立构建: %s\n",
					staleCleanFails, err, stale)
				return false
			}
		} else {
			staleCleanFails = 0
		}
	}
}

// lockHolderAlive 判断锁目录的持有进程是否存活。pid 文件缺失/形态异常按活
// 处理：持有者可能刚建锁还没写 pid（µs 级窗口），此时清除会把持锁者的锁拆
// 掉——这类孤儿靠锁目录 mtime 宽限期甄别，甄别不了的自旋超时降级兜底。
func lockHolderAlive(lockDir string) bool {
	raw, err := os.ReadFile(filepath.Join(lockDir, "pid"))
	if err != nil {
		if st, serr := os.Stat(lockDir); serr == nil && time.Since(st.ModTime()) > 10*time.Second {
			return false // 建锁后迟迟不写 pid：建锁进程已崩的孤儿锁
		}
		return true
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return true
	}
	return processAlive(pid)
}

// buildServerBinary 执行 go build（cwd=项目根）。-s -w 剥调试信息减小体积、
// 提速链接，不留开关：panic 栈走 pclntab 不受影响，测试里 dlv attach 子进程
// 不是支持的场景。是否需要重链由 Go buildid 决定。
func buildServerBinary(t *testing.T, root, outPath string) {
	t.Helper()
	buildInvocations.Add(1)
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", outPath, "./cmd/server")
	cmd.Dir = root
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("构建服务二进制失败: %v\n%s", err, output)
	}
}

// copyExecutable 把稳定产物 copy 到用例可 exec 的路径并补可执行位（显式
// Chmod 兜 umask）。锁内调用：不会读到半截产物。
func copyExecutable(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatalf("读稳定产物失败 %s: %v", src, err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatalf("写用例副本失败 %s: %v", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatalf("copy 用例副本失败 %s → %s: %v", src, dst, err)
	}
	if err := out.Close(); err != nil {
		t.Fatalf("收口用例副本失败 %s: %v", dst, err)
	}
	if err := os.Chmod(dst, 0o755); err != nil {
		t.Fatalf("补用例副本可执行位失败 %s: %v", dst, err)
	}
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
		defer func() { _ = logFile.Close() }()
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
			_ = resp.Body.Close()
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
	defer func() { _ = f.Close() }()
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
