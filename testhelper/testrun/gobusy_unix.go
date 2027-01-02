//go:build darwin || linux

package main

import "os/exec"

// listProcesses 经 ps 取全机进程表（pid / uid / ppid / comm）；ps 不可用即报错
func listProcesses() ([]procEntry, error) {
	out, err := exec.Command("ps", "-axo", "pid=,uid=,ppid=,comm=").Output()
	if err != nil {
		return nil, err
	}
	return parsePsOutput(string(out))
}
