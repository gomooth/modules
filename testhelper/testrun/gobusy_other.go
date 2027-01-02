//go:build !darwin && !linux

package main

import "errors"

// listProcesses 非 Unix 平台没有 ps：报错，调用方按「有 go 进程」维持常规窗口
func listProcesses() ([]procEntry, error) {
	return nil, errors.New("ps 不可用")
}
