package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// slotStaleAge 槽位目录的超龄线：目录超龄视为遗留（进程被信号杀掉时注销未及执行，
// 靠下次计数自愈），一并防 pid 复用误计
const slotStaleAge = 2 * time.Hour

// slotDirPath 槽位目录：TESTRUN_SLOTS_DIR 覆盖，缺省临时目录下按用户隔离的固定路径。
// 用确定性路径而非 MkdirTemp，多路并发共用同一份计数。
func slotDirPath(getenv func(string) string) string {
	if v := getenv("TESTRUN_SLOTS_DIR"); v != "" {
		return v
	}
	return filepath.Join(os.TempDir(), "qst-testrun-"+strconv.Itoa(os.Getuid()))
}

// registerSlot 登记本进程槽位：以 pid 为目录名，内写 cmdline/cwd/started 便于诊断。
// 尽力而为：失败只少算本路并发，不阻断测试执行。
func registerSlot(dir string, argv []string) error {
	path := filepath.Join(dir, strconv.Itoa(os.Getpid()))
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	cwd, _ := os.Getwd()
	for name, content := range map[string]string{
		"cmdline": strings.Join(argv, "\x00"),
		"cwd":     cwd,
		"started": time.Now().Format(time.RFC3339Nano),
	} {
		if err := os.WriteFile(filepath.Join(path, name), []byte(content+"\n"), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// recordSlotCmdline 回写槽位 cmdline：登记先于 -p 注入发生，最终命令落盘便于诊断
func recordSlotCmdline(dir string, argv []string) {
	path := filepath.Join(dir, strconv.Itoa(os.Getpid()), "cmdline")
	_ = os.WriteFile(path, []byte(strings.Join(argv, "\x00")+"\n"), 0o600)
}

// countSlots 统计活跃并发路数并自愈：pid 不存活或目录超龄的槽位直接删除，
// 其余计入路数。目录 mtime 即登记时刻（写诊断文件会刷新它）。
func countSlots(dir string, now time.Time) int {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	live := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue // 非槽位命名的条目不认识，不碰
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if !pidAlive(pid) || now.Sub(info.ModTime()) > slotStaleAge {
			_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
			continue
		}
		live++
	}
	return live
}

// releaseSlot 注销本进程槽位。进程被信号杀掉时到不了这里，残留由下次 countSlots 自愈。
func releaseSlot(dir string) {
	_ = os.RemoveAll(filepath.Join(dir, strconv.Itoa(os.Getpid())))
}

// computeP 由核数、内存总量与活跃路数计算 go test 的 -p：
// base = min(NumCPU, max(1, memGB/2))（每路按 2G 内存估，内存未知时以核数为基数），
// p = max(1, base/N)。
func computeP(numCPU int, memTotal uint64, active int) int {
	base := numCPU
	if base < 1 {
		base = 1
	}
	if memTotal > 0 {
		byMem := int(memTotal / (2 << 30))
		if byMem < 1 {
			byMem = 1
		}
		if byMem < base {
			base = byMem
		}
	}
	if active < 1 {
		active = 1
	}
	if p := base / active; p > 1 {
		return p
	}
	return 1
}

// compileSubcommands 注入 -p 的 go 子命令：测试、构建、静态检查吃同一份 CPU/内存，
// 都按活跃路数均分；其余子命令（mod、run、env…）与非 go 命令原样透传。
var compileSubcommands = map[string]bool{"test": true, "build": true, "vet": true}

// injectP 编译类子命令（test/build/vet）且未显式给 -p 时在子命令名后注入 -p，其余命令原样返回
func injectP(argv []string, p int) []string {
	if len(argv) < 2 || filepath.Base(argv[0]) != "go" || !compileSubcommands[argv[1]] {
		return argv
	}
	for _, arg := range argv[2:] {
		if arg == "-p" || strings.HasPrefix(arg, "-p=") {
			return argv
		}
	}
	out := make([]string, 0, len(argv)+2)
	out = append(out, argv[:2]...)
	out = append(out, "-p", strconv.Itoa(p))
	return append(out, argv[2:]...)
}
