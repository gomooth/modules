// Package main 测试运行资源协调器：测试命令统一经它启动。启动前做两件卫生——
// 清理被中断的编译留下的临时目录、在缓存盘紧张时回收 GOCACHE；
// 再按当前活跃并发路数均分机器资源，给 go 的编译类子命令（test / build / vet）
// 注入合适的 -p；mooth 的收尾编译自检也经它启动。
// go test 另走多路执行：把包按 go 的测试产物命名拆成若干路、各路带 -p 与
// -o <缓存目录>/（产物落稳定路径）并以 -ldflags "-s -w" 瘦身，槽位池调度、
// 同一缓存目录单路锁；任一条件不成即回落裸跑（不注入 -o，-p 与 strip 照旧）。
// CI 环境或 TESTRUN_OFF=1 时不做任何协调，只透传命令。
//
// 用法：go run ./testhelper/testrun [--check] [-v] -- <command> [args...]
//
// 环境变量：
//
//	TESTRUN_P             覆盖自动计算的 -p 值
//	TESTRUN_OFF           置 1 关闭协调，等价 CI 态透传
//	TESTRUN_SLOTS_DIR     槽位目录覆盖（缺省临时目录下按用户隔离）
//	TESTRUN_MIN_FREE      磁盘紧张阈值，可用比低于它触发回收（缺省 0.05）
//	TESTRUN_RESIDUE_HOURS 编译残留的超龄小时数，0 关闭（缺省 2）
//	TESTRUN_TESTBIN_DIR   测试二进制缓存目录覆盖（缺省 <项目根>/.dist/testbin；.dist 未被 git 忽略则不缓存）
//	TESTRUN_TESTBIN_DAYS  缓存产物超龄天数，0 关闭清理（缺省 30）
//	TESTRUN_STRIP         置 0 关闭 -s -w（注入 -o 时仍补 -w）
package main

import (
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultMinFree      = 0.05
	defaultResidueHours = 2
)

func main() {
	check := flag.Bool("check", false, "只做体检（残留与磁盘卫生、槽位与 -p 计算、测试二进制缓存预判），不执行命令")
	verbose := flag.Bool("v", false, "打印明细")
	flag.Parse()

	if *check {
		runCheck(*verbose)
		return
	}
	argv := flag.Args()
	if len(argv) == 0 {
		fmt.Fprintln(os.Stderr, "用法: testrun [--check] [-v] -- <command> [args...]")
		os.Exit(2)
	}
	// 跳过判定在先：CI 态不登记槽位、不做卫生，直接透传
	if shouldSkip(os.Getenv) {
		os.Exit(runChild(argv))
	}
	os.Exit(coordinate(argv, *verbose))
}

// coordinate 协调主流程：残留清理 → 磁盘卫生 → 槽位计数算 -p → 注入 → exec → 注销。
// go test 优先走多路执行（注入路自带 -p，不经 injectP），条件不成回落裸跑。
// 返回子进程退出码；注销槽位经 defer 完成，进程被信号杀掉时留给下次自愈。
func coordinate(argv []string, verbose bool) int {
	now := time.Now()
	env := os.Getenv
	cwd, _ := os.Getwd()
	gotmpdir, cacheDir := goEnvTmpAndCache()

	residue := cleanResidue(tmpRoot(gotmpdir), residueMaxAge(env), now)
	disk := diskHygiene(cacheRoot(cacheDir), tmpRoot(gotmpdir), minFree(env), now, verbose)

	slotRoot := slotDirPath(env)
	if err := registerSlot(slotRoot, argv); err != nil && verbose {
		fmt.Fprintf(os.Stderr, "testrun: 槽位登记失败（仅影响并发均分）: %v\n", err)
	}
	n := countSlots(slotRoot, now)
	defer releaseSlot(slotRoot)

	memTotal := memTotalBytes()
	p := computeP(runtime.NumCPU(), memTotal, n)
	if override := parsePOverride(env("TESTRUN_P")); override > 0 {
		p = override
	}

	// 注入路：go test 运行态、缓存目录可解析、锁可得、包参数可装配——在 injectP 之前判定，
	// 各路命令自带 -p。缓存锁随多路执行结束交还；回落裸跑则立即交还，不持锁跑裸跑
	testbin, parts := "off", 0
	var release func()
	defer func() {
		if release != nil {
			release()
		}
	}()
	if isGoTestRun(argv) {
		if dir, ok := resolveTestbinDir(env, cwd); ok {
			if r, ok := acquireTestbin(dir, now); ok {
				release = r
				pruneTestbin(dir, testbinMaxAge(env), now)
				testbin = "on"
				if plan, ok := planTestRun(argv, p, env); ok {
					// 各路产物子目录先建好：go test 不代建 -o 目录
					if err := mkdirRouteDirs(dir, len(plan.routes)); err != nil {
						fmt.Fprintf(os.Stderr, "testrun: 缓存子目录创建失败: %v\n", err)
					} else {
						parts = len(plan.routes)
						fmt.Fprintln(os.Stderr, formatSummary(n, p, memTotal, disk.cacheSpace, disk.cacheKnown, residue, testbin, parts))
						return runRoutes(plan.routes, func(r route) *exec.Cmd {
							argv := buildRouteArgv(r, plan.ldflags, dir, plan.args)
							return exec.Command(argv[0], argv[1:]...)
						}, 0)
					}
				}
				// 回落裸跑：锁一交就落裸跑——持锁跑裸跑会让并发的第二路把整段裸跑误判成 busy；
				// 摘要如实报 off
				release()
				release = nil
				testbin = "off"
			} else {
				testbin = "busy"
			}
		}
	}
	argv = injectP(argv, p)
	if isGoTestRun(argv) {
		if args, ok := splitTestArgs(argv[2:]); ok {
			if ld, ok := stripLdflags(env, false, args); ok {
				out := make([]string, 0, len(argv)+2)
				out = append(out, argv[:2]...)
				out = append(out, "-ldflags", ld)
				argv = append(out, argv[2:]...)
			}
		}
	}
	recordSlotCmdline(slotRoot, argv)

	fmt.Fprintln(os.Stderr, formatSummary(n, p, memTotal, disk.cacheSpace, disk.cacheKnown, residue, testbin, parts))

	return runChild(argv)
}

// tmpRoot 编译临时目录根：go env GOTMPDIR，未设则系统临时目录
func tmpRoot(gotmpdir string) string {
	if gotmpdir != "" {
		return gotmpdir
	}
	return os.TempDir()
}

// cacheRoot GOCACHE 目录：go env 未给出则退化到系统临时目录（同盘体检仍成立）
func cacheRoot(gocache string) string {
	if gocache != "" {
		return gocache
	}
	return os.TempDir()
}

// goEnvTmpAndCache 一次 go env 子进程同时读 GOTMPDIR 与 GOCACHE；失败返回空串
func goEnvTmpAndCache() (gotmpdir, gocache string) {
	out, err := exec.Command("go", "env", "GOTMPDIR", "GOCACHE").Output()
	if err != nil {
		return "", ""
	}
	return splitGoEnvTwo(string(out))
}

// splitGoEnvTwo 拆 go env 两项输出：去掉末尾换行后须恰两行（未设项为空行），
// 否则整体判失败返回空串
func splitGoEnvTwo(data string) (string, string) {
	lines := strings.Split(data, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) != 2 {
		return "", ""
	}
	return strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1])
}

// runCheck 体检模式：只做卫生与槽位计数并打印，不登记槽位、不执行命令。
// 槽位数按实跑口径 +1（真跑时自身占一槽）；测试二进制缓存只做预判——缓存目录
// 可解析即 on（不取锁、不探忙），否则 off。
func runCheck(verbose bool) {
	now := time.Now()
	env := os.Getenv
	cwd, _ := os.Getwd()
	gotmpdir, cacheDir := goEnvTmpAndCache()

	residue := cleanResidue(tmpRoot(gotmpdir), residueMaxAge(env), now)
	disk := diskHygiene(cacheRoot(cacheDir), tmpRoot(gotmpdir), minFree(env), now, verbose)

	memTotal := memTotalBytes()
	n := countSlots(slotDirPath(env), now) + 1
	p := computeP(runtime.NumCPU(), memTotal, n)
	if override := parsePOverride(env("TESTRUN_P")); override > 0 {
		p = override
	}
	testbin := "off"
	if _, ok := resolveTestbinDir(env, cwd); ok {
		testbin = "on"
	}

	fmt.Fprintln(os.Stderr, formatSummary(n, p, memTotal, disk.cacheSpace, disk.cacheKnown, residue, testbin, 0))
}

// shouldSkip 协调跳过判定：CI 托管环境单容器独占、盘小，资源由平台管理，直接透传
func shouldSkip(getenv func(string) string) bool {
	return getenv("CI") == "true" ||
		getenv("GITHUB_ACTIONS") == "true" ||
		getenv("GITLAB_CI") == "true" ||
		getenv("TESTRUN_OFF") == "1"
}

// parsePOverride 解析 TESTRUN_P 覆盖值；未设置或非法返回 0（不覆盖）
func parsePOverride(raw string) int {
	if raw == "" {
		return 0
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		return 0
	}
	return v
}

// residueMaxAge 编译残留的超龄线；0 表示关闭
func residueMaxAge(getenv func(string) string) time.Duration {
	hours := defaultResidueHours
	if raw := getenv("TESTRUN_RESIDUE_HOURS"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			hours = v
		}
	}
	return time.Duration(hours) * time.Hour
}

// minFree 磁盘紧张阈值（可用比）
func minFree(getenv func(string) string) float64 {
	if raw := getenv("TESTRUN_MIN_FREE"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v >= 0 && v < 1 {
			return v
		}
	}
	return defaultMinFree
}

// formatSummary 一行摘要：活跃路数、注入的 -p、内存总量、GOCACHE 所在盘余量、清理的残留数、
// 测试二进制缓存状态（on 注入 / off 裸跑 / busy 锁被他路持有）；路数仅在 on 且已展开
// （parts>0）时追加——体检模式只预判状态、无路数
func formatSummary(slots, p int, memTotal uint64, space fsSpace, spaceKnown bool, residue int, testbin string, parts int) string {
	mem := "?"
	if memTotal > 0 {
		mem = fmt.Sprintf("%dG", memTotal>>30)
	}
	cacheFree := "?"
	if spaceKnown && space.total > 0 {
		percent := int(math.Round(freeRatio(space) * 100))
		cacheFree = fmt.Sprintf("%.1fG(%d%%)", float64(space.avail)/(1<<30), percent)
	}
	summary := fmt.Sprintf("testrun: slots=%d -p=%d mem=%s gocache_free=%s residue=%d testbin=%s",
		slots, p, mem, cacheFree, residue, testbin)
	if testbin == "on" && parts > 0 {
		summary += fmt.Sprintf(" parts=%d", parts)
	}
	return summary
}

// runChild 启动子命令：透传 stdio 与退出码；子进程独立成组，收到的终止信号
// 转发给整组（Ctrl+C 等能完整传导到 go test 全家）。
func runChild(argv []string) int {
	return runChildHooked(argv, nil)
}

// runChildHooked 同 runChild；beforeStart 在信号转发就位之后、子进程启动之前被调（nil 不调），
// 供测试把信号精确落进 Start 期间的登记窗。
func runChildHooked(argv []string, beforeStart func()) int {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = parentProcAttr()
	// Notify 先于 Start：Start 与 Notify 之间到达的信号不会被缺省处置直接杀死本进程
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, forwardSignals()...)
	done := make(chan struct{})
	var mu sync.Mutex // 保护 pid 与 lastSig：转发器与 Start 后的登记同锁，两路径必恰一次投递
	pid := 0
	var lastSig os.Signal
	go func() {
		defer signal.Stop(sigCh)
		for {
			select {
			case sig := <-sigCh:
				mu.Lock()
				lastSig = sig
				if pid > 0 {
					killGroup(pid, sig)
				}
				mu.Unlock()
			case <-done:
				return
			}
		}
	}()
	if beforeStart != nil {
		beforeStart()
	}
	if err := cmd.Start(); err != nil {
		close(done)
		fmt.Fprintf(os.Stderr, "testrun: 启动命令失败: %v\n", err)
		return 127
	}
	mu.Lock()
	pid = cmd.Process.Pid
	// 信号可能落在 Start 期间：转发器拿到锁时子进程尚未登记、无从投递，且信号已消费不会重放——
	// 登记后按已到的信号立即补杀
	if lastSig != nil {
		killGroup(pid, lastSig)
	}
	mu.Unlock()
	err := cmd.Wait()
	close(done)
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if code := exitErr.ExitCode(); code >= 0 {
			return code
		}
		// 子进程被信号终止：按 shell 惯例以 128+信号值退出
		if code := signaledExitCode(exitErr); code > 0 {
			return code
		}
		return 1
	}
	fmt.Fprintf(os.Stderr, "testrun: 命令执行异常: %v\n", err)
	return 1
}
