package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// idleResidueAge 机器上没有 go 工具链进程时的残留判定窗口：没有进程在用，go-build* 必是残留
const idleResidueAge = time.Minute

// procEntry 进程表一行
type procEntry struct {
	pid, ppid, uid int
	name           string // comm 原文（macOS 为全路径，Linux 为进程名）
}

// goToolchainNames 精确进程名（取 comm 末段）
var goToolchainNames = map[string]bool{"go": true, "compile": true, "link": true}

// psLineRe `ps -axo pid=,uid=,ppid=,comm=` 的一行：三个数值字段，余下整体为进程名（路径可含空格）
var psLineRe = regexp.MustCompile(`^\s*(\d+)\s+(\d+)\s+(\d+)\s+(.+?)\s*$`)

// parsePsOutput 解析 ps 输出；任一行不匹配即报错——调用方按「拿不到进程表」判忙
func parsePsOutput(out string) ([]procEntry, error) {
	var procs []procEntry
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		m := psLineRe.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("ps 行无法解析: %q", line)
		}
		pid, _ := strconv.Atoi(m[1])
		uid, _ := strconv.Atoi(m[2])
		ppid, _ := strconv.Atoi(m[3])
		procs = append(procs, procEntry{pid: pid, uid: uid, ppid: ppid, name: m[4]})
	}
	return procs, nil
}

// ancestorPids 本进程沿 ppid 上溯到根的祖先集合（含自身）；表不全时到断链为止
func ancestorPids(procs []procEntry, self int) map[int]bool {
	byPid := make(map[int]int, len(procs)) // pid → ppid
	for _, p := range procs {
		byPid[p.pid] = p.ppid
	}
	out := map[int]bool{self: true}
	for pid, ok := byPid[self]; ok && pid != 0 && !out[pid]; pid, ok = byPid[pid] {
		out[pid] = true
	}
	return out
}

// goToolchainBusy 存在「给定 uid、不在本进程祖先链（协调器经 go run 启动，父 go 进程不算）、
// comm 末段精确为 go/compile/link」的进程即为忙；进程表拿不到也判忙（保守：维持常规窗口）
func goToolchainBusy(procs []procEntry, listErr error, self, uid int) bool {
	if listErr != nil {
		return true
	}
	ancestors := ancestorPids(procs, self)
	for _, p := range procs {
		if p.uid == uid && !ancestors[p.pid] && goToolchainNames[filepath.Base(p.name)] {
			return true
		}
	}
	return false
}

// residueWindow 残留判定窗口：忙 → residueMaxAge(env)；不忙 → 不超过 idleResidueAge；显式关闭（0）仍关闭
func residueWindow(busy bool, getenv func(string) string) time.Duration {
	window := residueMaxAge(getenv)
	if !busy && window > idleResidueAge {
		window = idleResidueAge
	}
	return window
}
