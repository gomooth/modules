package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTrimpathState(t *testing.T) {
	cases := []struct {
		name    string
		argv    []string
		goflags string
		want    trimState
	}{
		{"argv 与 GOFLAGS 均未给", []string{"go", "test", "./..."}, "", trimAbsent},
		{"argv 显式 -trimpath", []string{"go", "test", "-trimpath", "./..."}, "", trimOn},
		{"argv 显式 -trimpath=true", []string{"go", "test", "-trimpath=true", "./..."}, "", trimOn},
		{"argv 显式 -trimpath=false", []string{"go", "test", "-trimpath=false", "./..."}, "", trimOff},
		{"argv 后者覆盖前者", []string{"go", "test", "-trimpath=false", "-trimpath", "./..."}, "", trimOn},
		{"argv 优先于 GOFLAGS", []string{"go", "test", "-trimpath=false", "./..."}, "-trimpath", trimOff},
		{"GOFLAGS 含 token", []string{"go", "test", "./..."}, "-mod=mod -trimpath", trimOn},
		{"GOFLAGS 含 =true", []string{"go", "test", "./..."}, "-trimpath=true", trimOn},
		{"GOFLAGS 含 =false", []string{"go", "test", "./..."}, "-trimpath=false", trimOff},
		{"-- 之后的透传参数不算", []string{"go", "test", "./...", "--", "-trimpath"}, "", trimAbsent},
		{"非 go test 命令", []string{"go", "build", "./..."}, "-trimpath", trimAbsent},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, trimpathState(c.argv, c.goflags))
		})
	}
}
