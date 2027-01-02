package main

import "strings"

// trimState 一次 go test 调用的 -trimpath 态：trimAbsent（argv 与 GOFLAGS 均未给——
// 协调器注入 -o 时一并注入 -trimpath，产物才可跨目录共享）/ trimOn（显式生效）/
// trimOff（显式 -trimpath=false，尊重，不注入）
type trimState int

const (
	trimAbsent trimState = iota
	trimOn
	trimOff
)

// trimpathState argv 显式旗标优先（以最后一个 -trimpath / -trimpath=true|false 为准），
// 其次 go env GOFLAGS（空格切分）；二者皆无为 trimAbsent。只看 "--" 之前的参数；
// 非 go test 命令恒 trimAbsent（不注入）。
func trimpathState(argv []string, goflags string) trimState {
	if len(argv) < 2 || argv[1] != "test" {
		return trimAbsent
	}
	state, found := scanTrimpath(argv[2:])
	if !found {
		state, found = scanTrimpath(strings.Fields(goflags))
	}
	if !found {
		return trimAbsent
	}
	return state
}

// scanTrimpath 在 token 列表里找最后一个 trimpath 旗标；遇 "--" 停止
func scanTrimpath(tokens []string) (trimState, bool) {
	var state trimState
	found := false
	for _, tok := range tokens {
		if tok == "--" {
			break
		}
		switch tok {
		case "-trimpath", "-trimpath=true":
			state, found = trimOn, true
		case "-trimpath=false":
			state, found = trimOff, true
		}
	}
	return state, found
}
