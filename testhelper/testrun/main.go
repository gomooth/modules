// Package main 测试运行资源协调器：测试命令统一经它启动。启动前做四件卫生——
// 清理被中断的编译留下的临时目录（机器上无 go 进程时判定窗口放宽）、GOCACHE 超预算时按
// 最久未用修剪到预算的 75%、缓存盘紧张时回收 GOCACHE、测试二进制缓存按模块清超龄产物；
// 再按当前活跃并发路数均分机器资源，给 go 的编译类子命令（test / build / vet）
// 注入合适的 -p；mooth 的收尾编译自检也经它启动。
// go test 另走多路执行：把包按 go 的测试产物命名拆成若干路、各路带 -p 与
// -o <缓存目录>/（产物落稳定路径；argv 与 GOFLAGS 均未给 -trimpath 时一并注入）并以
// -ldflags "-s -w" 瘦身，槽位池调度；产物按模块落用户缓存目录（多 worktree 共享一套），
// 共享锁忙则落本树私有子目录，私有也忙则回落裸跑（不注入 -o，-p 与 strip 照旧）。
// CI 环境或 TESTRUN_OFF=1 时不做任何协调，只透传命令。
//
// 用法：go run ./testhelper/testrun [--check | --clean] [-v] -- <command> [args...]
//
// --check  只做体检不执行命令；--clean  清本模块全部测试二进制缓存，无 go 进程时一并清编译残留
//
// 环境变量：
//
//	TESTRUN_P             覆盖自动计算的 -p 值
//	TESTRUN_OFF           置 1 关闭协调，等价 CI 态透传
//	TESTRUN_SLOTS_DIR     槽位目录覆盖（缺省临时目录下按用户隔离）
//	TESTRUN_MIN_FREE      磁盘紧张阈值，可用比低于它触发回收（缺省 0.05）
//	TESTRUN_GOCACHE_MAX_GB GOCACHE 体积预算（GB，缺省 16，0 关闭）：超预算按最久未用修剪到 75%
//	TESTRUN_RESIDUE_HOURS 编译残留的超龄小时数，0 关闭（缺省 2；机器上无 go/compile/link 进程时放宽为 1 分钟）
//	TESTRUN_TESTBIN_DIR   测试二进制缓存目录覆盖——指定即回到单目录旧语义（缺省 <用户缓存目录>/go-testbin/<模块键>/；
//	                      多 worktree 共享，trimpath 关闭或共享锁忙时落 <worktree 键>/ 私有子目录）
//	TESTRUN_TESTBIN_DAYS  缓存产物超龄天数，0 关闭清理（缺省 5；清理按模块全扫，孤儿 worktree 目录即时回收）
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
	"path/filepath"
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
	clean := flag.Bool("clean", false, "清扫：删本模块全部测试二进制缓存；无 go 进程时一并清编译残留（近 1 分钟内有动静的目录保留；不执行命令）")
	verbose := flag.Bool("v", false, "打印明细")
	flag.Parse()

	if *check && *clean {
		fmt.Fprintln(os.Stderr, "用法: testrun [--check | --clean] [-v] -- <command> [args...]")
		os.Exit(2)
	}
	if *clean {
		procs, listErr := listProcesses()
		os.Exit(runClean(goToolchainBusy(procs, listErr, os.Getpid(), os.Getuid())))
	}
	if *check {
		runCheck(*verbose)
		return
	}
	argv := flag.Args()
	if len(argv) == 0 {
		fmt.Fprintln(os.Stderr, "用法: testrun [--check | --clean] [-v] -- <command> [args...]")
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
	gotmpdir, cacheDir, goflags := goEnvTmpCacheFlags()

	procs, listErr := listProcesses()
	busy := goToolchainBusy(procs, listErr, os.Getpid(), os.Getuid())
	residue := cleanResidue(tmpRoot(gotmpdir), residueWindow(busy, env), now)
	cacheSpace, _ := diskSpace(cacheRoot(cacheDir))
	gocacheBudget(cacheRoot(cacheDir), cacheStampPath(slotDirPath(env), cacheRoot(cacheDir)), freeRatio(cacheSpace), false, env, now)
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
		trim := trimpathState(argv, goflags)
		root, _ := findProjectRoot(cwd)
		base, explicit, ok := testbinBase(env, os.UserCacheDir, root, gitCommonDir)
		if ok {
			params := testbinParams{base: base, trim: trim}
			if explicit {
				params.explicit = base
			} else {
				params.worktreeDir = filepath.Join(base, worktreeKey(root))
			}
			for _, c := range planTestbin(params) {
				r, acquired := acquireTestbin(c.dir, now)
				if !acquired {
					continue // 共享锁忙：试私有候选；私有也忙则循环结束、保持 off
				}
				release = r
				testbin = c.state
				dir := c.dir
				if explicit {
					pruneTestbin(dir, testbinMaxAge(env), now)
				} else {
					if c.state == "private" {
						_ = writeWorktreeMarker(dir, root)
					}
					if c.state == "shared" {
						// 本树先落私有时留下的冗余副本：赶在模块整理之前回收——整理会删空路目录、
						// 刷新目录 mtime，回收判定的新鲜度检查就再也看不到它的真实闲置时间
						discardOwnPrivateDir(params.worktreeDir, now)
					}
					pruneTestbinModule(base, dir, testbinMaxAge(env), now)
					if c.state == "shared" {
						// 模块级整理只在共享锁下做一次：写身份标记、回收兄弟模块的孤儿目录
						_ = writeModuleMarker(base, moduleID(root, gitCommonDir))
						pruneSiblingModules(filepath.Dir(base), base, testbinMaxAge(env), now)
					}
					cleanLegacyTestbin(root)
				}
				if plan, ok := planTestRun(argv, p, env, trim); !ok {
					// 装配对同一 argv 是确定性的：换候选目录也不会成，直接落裸跑
				} else if err := mkdirRouteDirs(dir, len(plan.routes)); err != nil {
					// 各路产物子目录先建好：go test 不代建 -o 目录
					fmt.Fprintf(os.Stderr, "testrun: 缓存子目录创建失败: %v\n", err)
				} else {
					parts = len(plan.routes)
					fmt.Fprintln(os.Stderr, formatSummary(n, p, memTotal, disk.cacheSpace, disk.cacheKnown, residue, testbin, parts))
					return runRoutes(plan.routes, func(r route) *exec.Cmd {
						argv := buildRouteArgv(r, plan.ldflags, dir, plan.trimInject, plan.args)
						return exec.Command(argv[0], argv[1:]...)
					}, 0)
				}
				// 回落裸跑：锁一交就落裸跑——持锁跑裸跑会让并发的第二路把整段裸跑误判成锁忙；
				// 摘要如实报 off。装配失败不再试下一候选（同 argv 必然同样失败）
				release()
				release = nil
				testbin = "off"
				break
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

// goEnvTmpCacheFlags 一次 go env 子进程同时读 GOTMPDIR、GOCACHE 与 GOFLAGS；失败返回空串
func goEnvTmpCacheFlags() (gotmpdir, gocache, goflags string) {
	out, err := exec.Command("go", "env", "GOTMPDIR", "GOCACHE", "GOFLAGS").Output()
	if err != nil {
		return "", "", ""
	}
	return splitGoEnvThree(string(out))
}

// splitGoEnvThree 拆 go env 三项输出：去掉末尾换行后须恰三行（未设项为空行），
// 否则整体判失败返回空串
func splitGoEnvThree(data string) (string, string, string) {
	lines := strings.Split(data, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) != 3 {
		return "", "", ""
	}
	return strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1]), strings.TrimSpace(lines[2])
}

// runCheck 体检模式：只做卫生与槽位计数并打印，不登记槽位、不执行命令。
// 槽位数按实跑口径 +1（真跑时自身占一槽）；测试二进制缓存只做预判——按落位决策的
// 首个候选报 shared / private（不取锁、不探忙；无命令行，trimpath 态只看 GOFLAGS），
// 目录不可解析则 off。
func runCheck(verbose bool) {
	now := time.Now()
	env := os.Getenv
	cwd, _ := os.Getwd()
	gotmpdir, cacheDir, goflags := goEnvTmpCacheFlags()

	procs, listErr := listProcesses()
	busy := goToolchainBusy(procs, listErr, os.Getpid(), os.Getuid())
	window := residueWindow(busy, env)
	if count, bytes := residueStats(tmpRoot(gotmpdir), window, now); count > 0 || !busy {
		fmt.Fprintln(os.Stderr, formatResidueLine(count, bytes, window))
	}
	residue := cleanResidue(tmpRoot(gotmpdir), window, now)
	cacheSpace, _ := diskSpace(cacheRoot(cacheDir))
	gocacheBudget(cacheRoot(cacheDir), cacheStampPath(slotDirPath(env), cacheRoot(cacheDir)), freeRatio(cacheSpace), true, env, now)
	disk := diskHygiene(cacheRoot(cacheDir), tmpRoot(gotmpdir), minFree(env), now, verbose)

	memTotal := memTotalBytes()
	n := countSlots(slotDirPath(env), now) + 1
	p := computeP(runtime.NumCPU(), memTotal, n)
	if override := parsePOverride(env("TESTRUN_P")); override > 0 {
		p = override
	}
	testbin := "off"
	if root, ok := findProjectRoot(cwd); ok {
		if base, explicit, ok := testbinBase(env, os.UserCacheDir, root, gitCommonDir); ok {
			params := testbinParams{base: base, trim: trimpathState([]string{"go", "test"}, goflags)}
			if explicit {
				params.explicit = base
			} else {
				params.worktreeDir = filepath.Join(base, worktreeKey(root))
			}
			if cands := planTestbin(params); len(cands) > 0 {
				testbin = cands[0].state
			}
		}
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

// formatResidueLine --check 的残留行：个数、体积与本次判定窗口（忙态 2h 线 / 闲态 1 分钟线，
// 「0 个」在两态下含义不同，窗口必须打出来）；窗口按整小时 / 整分钟 / 秒取粗粒度单位
func formatResidueLine(count int, bytes int64, window time.Duration) string {
	unit := "s"
	switch {
	case window >= time.Hour && window%time.Hour == 0:
		unit = "h"
		window /= time.Hour
	case window >= time.Minute && window%time.Minute == 0:
		unit = "m"
		window /= time.Minute
	default:
		window /= time.Second
	}
	return fmt.Sprintf("testrun: 编译残留 %d 个共 %.1fG（窗口 %d%s）", count, float64(bytes)/(1<<30), int64(window), unit)
}

// runClean --clean：清本模块全部测试二进制缓存（显式目录则只清该目录；跳过被存活进程持锁的目录）；
// 守卫成立（机器上无 go 进程）时一并清全部编译残留，不成立则打印原因跳过。
// 退出码：找不到项目根且未指定 TESTRUN_TESTBIN_DIR 才非零；守卫跳过仍为 0。
func runClean(goBusy bool) int {
	now := time.Now()
	env := os.Getenv
	cwd, _ := os.Getwd()
	root, rootOK := findProjectRoot(cwd)
	base, explicit, ok := testbinBase(env, os.UserCacheDir, root, gitCommonDir)
	if ok {
		fmt.Fprintf(os.Stderr, "testrun: 清理测试二进制缓存 %s（%d 个产物）\n", base, cleanTestbinAll(base, explicit, now))
		if !explicit {
			// 顺手回收兄弟模块的孤儿目录与超龄产物（仓库搬家 / 删除后留下的）
			pruneSiblingModules(filepath.Dir(base), base, testbinMaxAge(env), now)
		}
	} else if !rootOK {
		fmt.Fprintln(os.Stderr, "testrun: 找不到项目根（无 go.mod），也未指定 TESTRUN_TESTBIN_DIR")
		return 1
	}
	if goBusy {
		fmt.Fprintln(os.Stderr, "testrun: 检测到 go/compile/link 进程，跳过编译残留清理")
		return 0
	}
	gotmpdir, _, _ := goEnvTmpCacheFlags()
	fmt.Fprintf(os.Stderr, "testrun: 清理编译残留 %d 个\n", cleanResidueAll(tmpRoot(gotmpdir), now))
	return 0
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
// 测试二进制缓存状态（shared / private 注入态，off 裸跑）；路数仅在注入态且已展开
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
	if testbin != "off" && parts > 0 {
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
