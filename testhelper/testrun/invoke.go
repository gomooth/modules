package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// isGoTestRun 判定是否为 go test 运行态（可注入 -o 的形态）：go 命令的 test 子命令，
// 且未带 -c（只编译不运行）、显式 -o / -o=（产物路径用户已定）、-failfast（分区后
// 跨路失效，语义漂移）。"--" 之后的透传参数同样纳入扫描，宁可少注入。
func isGoTestRun(argv []string) bool {
	if len(argv) < 2 || filepath.Base(argv[0]) != "go" || argv[1] != "test" {
		return false
	}
	for _, arg := range argv[2:] {
		switch {
		case arg == "-c", arg == "-o", strings.HasPrefix(arg, "-o="), arg == "-failfast":
			return false
		}
	}
	return true
}

// testPlan 一次 go test 多路执行的装配结果：路清单、要注入的 -ldflags 值（空串 =
// 不注入）、是否注入 -trimpath 与拆分后的参数
type testPlan struct {
	routes     []route
	ldflags    string
	trimInject bool // argv 与 GOFLAGS 均未给 -trimpath 时为 true，路命令注入之
	args       testArgs
}

// planTestRun 装配 go test（argv 完整命令行）的多路执行：拆分参数、展开包模式、分区分槽、
// 算 strip 值与 trimpath 注入位。任一环不成返回 false，调用方回落裸跑：参数是 .go 文件列表、
// 命令行显式给了 -p（槽位池不接管，否则路命令重复 -p 致总并发失守）、go list 失败、没有包。
func planTestRun(argv []string, p int, getenv func(string) string, trim trimState) (testPlan, bool) {
	args, ok := splitTestArgs(argv[2:])
	if !ok {
		return testPlan{}, false
	}
	for _, flag := range args.flags {
		if flag == "-p" || strings.HasPrefix(flag, "-p=") {
			return testPlan{}, false
		}
	}
	pkgs, err := listPackages(args.pkgs)
	if err != nil {
		return testPlan{}, false
	}
	routes := planRoutes(pkgs, p)
	if len(routes) == 0 {
		return testPlan{}, false
	}
	ld, _ := stripLdflags(getenv, true, args)
	return testPlan{routes: routes, ldflags: ld, trimInject: trim == trimAbsent, args: args}, true
}

// routeOutDir 一路的产物目录：<outDir>/r<路序号>。同名测试包被拆进不同路，各路独立子目录，
// 同名 .test 才不会互踩——同一个 -o 目录下 go test 会把它们写成同一个文件，每组每轮至少
// 一包失配重链。
func routeOutDir(outDir string, index int) string {
	return filepath.Join(outDir, "r"+strconv.Itoa(index))
}

// mkdirRouteDirs 为 n 路预先建好各自的产物子目录（go test 不代建）
func mkdirRouteDirs(outDir string, n int) error {
	for i := 0; i < n; i++ {
		if err := os.MkdirAll(routeOutDir(outDir, i), 0o700); err != nil {
			return err
		}
	}
	return nil
}

// buildRouteArgv 拼一路 go test 命令行：
// go test -p <slots> [-ldflags <ldflags>] [-trimpath] -o <outDir>/r<index>/ <r.pkgs...> <args.flags...> <args.rest...>；
// ldflags 为空串时省略整对（命令行已有 -ldflags 或 strip 关闭）；trimInject 为真时注入 -trimpath
// （argv 与 GOFLAGS 已显式给出则不再重复）。-o 以目录收尾（尾部分隔符），
// go test 据此把各包产物写成 <outDir>/r<index>/<包名>.test。
func buildRouteArgv(r route, ldflags string, outDir string, trimInject bool, args testArgs) []string {
	argv := make([]string, 0, 9+len(r.pkgs)+len(args.flags)+len(args.rest))
	argv = append(argv, "go", "test", "-p", strconv.Itoa(r.slots))
	if ldflags != "" {
		argv = append(argv, "-ldflags", ldflags)
	}
	if trimInject {
		argv = append(argv, "-trimpath")
	}
	argv = append(argv, "-o", routeOutDir(outDir, r.index)+"/")
	argv = append(argv, r.pkgs...)
	argv = append(argv, args.flags...)
	return append(argv, args.rest...)
}

// routeProc 一路的运行态：分到的槽数、子进程 pid 与捕获缓冲（非直通路用）
type routeProc struct {
	slots  int
	pid    int // 启动成功后的子进程 pid，0 = 未启动
	live   bool
	out    bytes.Buffer
	errOut bytes.Buffer
	done   bool // 已退出（含启动失败）且缓冲已写出
}

// exitEvent 一路退出的通知：路下标与 cmd.Wait 的结果
type exitEvent struct {
	index int
	err   error
}

// runRoutes 多路执行：slots>0 的路立即启动（各按自身槽数），slots==0 的排队；任一路退出
// 把释放的槽交给队首启动（单包路最多取自身包数，余量继续给下一位队首），总并发槽不超过
// 初始槽数总和。live 下标路直通 stdio（越界即无直通路），其余各路捕获 stdout/stderr，
// 退出时先 stdout 后 stderr 整块写出（testrun 自身写入经互斥串行）。
// 返回按路序第一个非零退出码（信号终止按 128+信号值，口径同 runChild）；收到的终止
// 信号转发给全部存活子进程组，此后不再启动排队路，未启动的路按该信号计退出码。
func runRoutes(routes []route, mk func(route) *exec.Cmd, live int) int {
	if len(routes) == 0 {
		return 0
	}
	procs := make([]routeProc, len(routes))
	queue := make([]int, 0, len(routes))
	capacity := 0
	for i, r := range routes {
		if r.slots > 0 {
			capacity += r.slots
		} else {
			queue = append(queue, i)
		}
	}
	if capacity == 0 {
		capacity = 1 // 无槽可分退化为逐路串行
	}
	used, finished := 0, 0
	failIdx, failCode := -1, 0

	var mu sync.Mutex // 保护 procs 共享态与 testrun 自身的 stdio 写出
	signaled, sigCode := false, 0
	var lastSig os.Signal // 最近一次转发过的信号：登记窗内补杀用
	done := make(chan exitEvent, len(routes))

	// Notify 先于 Start：Start 与 Notify 之间到达的信号不会被缺省处置直接杀死本进程
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, forwardSignals()...)
	defer signal.Stop(sigCh)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case sig := <-sigCh:
				mu.Lock()
				signaled = true
				sigCode = 1
				lastSig = sig
				if s, ok := sig.(syscall.Signal); ok {
					sigCode = 128 + int(s)
				}
				for i := range procs {
					if p := &procs[i]; !p.done && p.pid > 0 {
						killGroup(p.pid, sig)
					}
				}
				mu.Unlock()
			case <-stop:
				return
			}
		}
	}()

	// signalState 读信号标记与对应的退出码（128+信号值）
	signalState := func() (bool, int) {
		mu.Lock()
		defer mu.Unlock()
		return signaled, sigCode
	}
	// dequeue 弹出队首并占槽：单包路最多取自身包数；信号已到、无队或无槽返回 -1
	dequeue := func() (head, take int) {
		if halt, _ := signalState(); halt || len(queue) == 0 || capacity-used <= 0 {
			return -1, 0
		}
		head = queue[0]
		queue = queue[1:]
		take = capacity - used
		if n := len(routes[head].pkgs); n > 0 && take > n {
			take = n
		}
		used += take
		return head, take
	}

	var start func(i, slots int)
	var finish func(i, code int)
	var pump func()
	start = func(i, slots int) {
		p := &procs[i]
		p.slots = slots
		if halt, code := signalState(); halt {
			// 信号已到：不再启动，按该信号计退出码
			finish(i, code)
			return
		}
		r := routes[i]
		r.slots = slots
		r.index = i // 路序号按所在位置盖戳：手造的路也能拿到自己的产物子目录
		cmd := mk(r)
		cmd.Stdin = os.Stdin
		cmd.SysProcAttr = parentProcAttr()
		p.live = i == live
		if p.live {
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		} else {
			cmd.Stdout, cmd.Stderr = &p.out, &p.errOut
		}
		if err := cmd.Start(); err != nil {
			fmt.Fprintf(os.Stderr, "testrun: 启动命令失败: %v\n", err)
			finish(i, 127)
			return
		}
		mu.Lock()
		p.pid = cmd.Process.Pid
		// 信号可能落在 Start 期间：转发器拿到锁时本路 pid 还是 0、无从投递，且信号已消费不会
		// 重放——登记后按已到的信号立即补杀，两条路径（转发器先于登记 / 登记先于转发器）
		// 必有一次投递到位
		if signaled && lastSig != nil {
			killGroup(p.pid, lastSig)
		}
		mu.Unlock()
		go func() {
			done <- exitEvent{i, cmd.Wait()}
		}()
	}
	pump = func() {
		for {
			head, take := dequeue()
			if head < 0 {
				return
			}
			start(head, take)
		}
	}
	finish = func(i, code int) {
		p := &procs[i]
		mu.Lock()
		p.done = true
		if !p.live {
			if out := p.out.Bytes(); len(out) > 0 {
				_, _ = os.Stdout.Write(out)
			}
			if errOut := p.errOut.Bytes(); len(errOut) > 0 {
				_, _ = os.Stderr.Write(errOut)
			}
		}
		mu.Unlock()
		finished++
		if code != 0 && (failIdx < 0 || i < failIdx) {
			failIdx, failCode = i, code
		}
		used -= p.slots
		p.slots = 0
		pump() // 释放的槽交给队首
	}

	for i, r := range routes {
		if r.slots > 0 {
			used += r.slots
			start(i, r.slots)
		}
	}
	pump() // 初始槽位未分完（非 planRoutes 产出的槽位分布）时即刻补启动队首

	// abandonQueued 收到过信号时把排队路按该信号计退出码收尾（不再启动）。
	// 每轮等事件之前先查：信号先于首路启动到达时在跑的路可能全无，没有事件可等。
	abandonQueued := func() {
		if halt, code := signalState(); halt {
			for _, q := range queue {
				finish(q, code)
			}
			queue = queue[:0]
		}
	}
	for finished < len(routes) {
		abandonQueued()
		if finished >= len(routes) {
			break
		}
		ev := <-done
		mu.Lock()
		code := routeExitCode(ev.err)
		mu.Unlock()
		finish(ev.index, code)
	}
	close(stop)
	return failCode
}

// routeExitCode 把一路 cmd.Wait 的结果折成退出码，口径同 runChild：成功 0；*exec.ExitError
// 取退出码，信号终止按 128+信号值，识别不出按 1；其他执行异常打印后按 1
func routeExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if code := exitErr.ExitCode(); code >= 0 {
			return code
		}
		if code := signaledExitCode(exitErr); code > 0 {
			return code
		}
		return 1
	}
	fmt.Fprintf(os.Stderr, "testrun: 命令执行异常: %v\n", err)
	return 1
}
