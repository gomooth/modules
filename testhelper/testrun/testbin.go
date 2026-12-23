package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// defaultTestbinDays 缓存产物清理的超龄缺省天数
const defaultTestbinDays = 30

// testbinPlan 一次 go test 调用对测试二进制缓存的处置：state 取三态字面量——
// on（缓存启用并已注入）/ off（未走缓存）/ busy（缓存锁被其他进程持有），
// 与摘要 testbin= 字段的取值一一对应；dir 为缓存目录
type testbinPlan struct {
	state string
	dir   string
}

// findProjectRoot 从 cwd 逐级向上找含 go.mod 的项目根；找不到返回 false。
// 不改变进程 cwd，返回绝对路径。
func findProjectRoot(cwd string) (string, bool) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return "", false
	}
	for {
		if _, err := os.Stat(filepath.Join(abs, "go.mod")); err == nil {
			return abs, true
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return "", false
		}
		abs = parent
	}
}

// resolveTestbinDir 解析测试二进制缓存目录：TESTRUN_TESTBIN_DIR 显式给出即信任
// （用户显式选择，不再做忽略守卫）；否则取 <项目根>/.dist/testbin，且仅在 .dist
// 已被 git 忽略时启用——产物落盘不污染工作区。找不到项目根、不在 git 仓或
// 未忽略一律返回 false。
func resolveTestbinDir(getenv func(string) string, cwd string) (string, bool) {
	if dir := getenv("TESTRUN_TESTBIN_DIR"); dir != "" {
		return dir, true
	}
	root, ok := findProjectRoot(cwd)
	if !ok {
		return "", false
	}
	distDir := filepath.Join(root, ".dist")
	cmd := exec.Command("git", "check-ignore", "-q", distDir)
	cmd.Dir = root
	// 退出非零：未被忽略（1）、不在 git 仓（128）、git 不可用——一律不缓存
	if err := cmd.Run(); err != nil {
		return "", false
	}
	return filepath.Join(distDir, "testbin"), true
}

// acquireTestbin 取缓存目录的单路锁：.lock 以 O_CREAT|O_EXCL 创建并写入本进程
// pid，保证同一缓存目录同一时刻只有一路启用注入。锁已存在时按持有者判定——
// pid 存活且未超 slotStaleAge（与槽位同款 2h 超龄线）视为持有中，判忙返回
// false；内容未超龄即使不是合法 pid 也按持有计（持有者可能正处在「已创建、
// 未写完」的窗口，见 lockHeldByLiveProcess）；pid 已死、或锁已超龄（含内容非法
// 的超龄锁）的遗留锁删除后重试一次（重试再撞上仍判忙）。
// release 删除锁文件，尽力而为；进程被信号杀掉时到不了这里，残留由下次
// 死 pid / 超龄判定自愈。
func acquireTestbin(dir string, now time.Time) (func(), bool) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false
	}
	lock := filepath.Join(dir, ".lock")
	create := func() bool {
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return false
		}
		defer func() { _ = f.Close() }()
		if _, err = f.WriteString(strconv.Itoa(os.Getpid()) + "\n"); err != nil {
			// 半写锁不留盘：内容是本进程 pid，留着会被自己判忙
			_ = os.Remove(lock)
			return false
		}
		return true
	}
	if !create() {
		if lockHeldByLiveProcess(lock, now) {
			return nil, false
		}
		// 死 pid / 超龄：删遗留锁后重试一次（重试再撞上仍判忙）
		_ = os.Remove(lock)
		if !create() {
			return nil, false
		}
	}
	release := func() { _ = os.Remove(lock) }
	return release, true
}

// lockHeldByLiveProcess 判定锁文件是否被存活进程持有且未超龄。锁文件刚创建、
// pid 尚未写完（空内容或非法 pid）的窗口内，并发输家读到的是半写内容——此时
// 未超龄一律按持有计，不拆不重试，否则会把正在写入的锁当遗留拆掉、双方各自
// 拿锁；超龄才按遗留锁（可自愈）处理。进程已死、锁超龄、文件消失都不算持有。
func lockHeldByLiveProcess(lock string, now time.Time) bool {
	info, err := os.Stat(lock)
	if err != nil {
		return false
	}
	fresh := now.Sub(info.ModTime()) <= slotStaleAge
	raw, err := os.ReadFile(lock)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return fresh
	}
	return pidAlive(pid) && fresh
}

// pruneTestbin 递归清理缓存目录（含各路子目录 r<N>）中超龄的测试二进制产物（*.test 与
// *.test.exe），返回删除数；只按文件自身 mtime 判定，目录不看 mtime、不删；顶层锁文件与
// 其他文件不碰。maxAge<=0 视为关闭清理。
func pruneTestbin(dir string, maxAge time.Duration, now time.Time) int {
	if maxAge <= 0 {
		return 0
	}
	removed := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".test") && !strings.HasSuffix(name, ".test.exe") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if now.Sub(info.ModTime()) > maxAge && os.Remove(path) == nil {
			removed++
		}
		return nil
	})
	return removed
}

// testbinMaxAge 缓存产物清理的超龄线：TESTRUN_TESTBIN_DAYS 天数，缺省 30，
// 0 关闭清理；非法或负值回缺省
func testbinMaxAge(getenv func(string) string) time.Duration {
	days := defaultTestbinDays
	if raw := getenv("TESTRUN_TESTBIN_DAYS"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			days = v
		}
	}
	return time.Duration(days) * 24 * time.Hour
}

// stripLdflags 计算要注入的 -ldflags 值：缺省 "-s -w" 瘦身测试产物；
// TESTRUN_STRIP=0 关闭 strip，但注入了 -o（产物落缓存目录）时仍补 -w。
// 命令行已有 -ldflags（分离或等号形式）时尊重用户，不再注入。
func stripLdflags(getenv func(string) string, injectedO bool, args testArgs) (string, bool) {
	for _, flag := range args.flags {
		if flag == "-ldflags" || strings.HasPrefix(flag, "-ldflags=") {
			return "", false
		}
	}
	if getenv("TESTRUN_STRIP") == "0" {
		if injectedO {
			return "-w", true
		}
		return "", false
	}
	return "-s -w", true
}
