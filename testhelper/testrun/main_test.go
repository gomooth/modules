package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// envOf 环境变量查表桩：把 map 适配成 getenv 函数，用例不依赖真实进程环境
func envOf(m map[string]string) func(string) string {
	return func(key string) string { return m[key] }
}

func TestShouldSkip(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"无环境不跳过", map[string]string{}, false},
		{"CI 透传", map[string]string{"CI": "true"}, true},
		{"GitHub Actions 透传", map[string]string{"GITHUB_ACTIONS": "true"}, true},
		{"GitLab CI 透传", map[string]string{"GITLAB_CI": "true"}, true},
		{"显式关闭", map[string]string{"TESTRUN_OFF": "1"}, true},
		{"关闭值非 1 不跳过", map[string]string{"TESTRUN_OFF": "0"}, false},
		{"CI 非 true 不跳过", map[string]string{"CI": "1"}, false},
		{"CI 优先于显式关闭", map[string]string{"CI": "true", "TESTRUN_OFF": "0"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, shouldSkip(envOf(c.env)))
		})
	}
}

func TestParsePOverride(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{"", 0},
		{"2", 2},
		{"1", 1},
		{"0", 0},
		{"-3", 0},
		{"abc", 0},
	}
	for _, c := range cases {
		require.Equal(t, c.want, parsePOverride(c.raw), "TESTRUN_P=%q", c.raw)
	}
}

func TestResidueMaxAge(t *testing.T) {
	require.Equal(t, 2*time.Hour, residueMaxAge(envOf(nil)), "缺省 2 小时")
	require.Equal(t, time.Duration(0),
		residueMaxAge(envOf(map[string]string{"TESTRUN_RESIDUE_HOURS": "0"})), "0 关闭")
	require.Equal(t, 5*time.Hour,
		residueMaxAge(envOf(map[string]string{"TESTRUN_RESIDUE_HOURS": "5"})))
	require.Equal(t, 2*time.Hour,
		residueMaxAge(envOf(map[string]string{"TESTRUN_RESIDUE_HOURS": "abc"})), "非法值回缺省")
	require.Equal(t, 2*time.Hour,
		residueMaxAge(envOf(map[string]string{"TESTRUN_RESIDUE_HOURS": "-1"})), "负值回缺省")
}

func TestMinFree(t *testing.T) {
	require.InDelta(t, 0.05, minFree(envOf(nil)), 1e-9, "缺省 0.05")
	require.InDelta(t, 0.1, minFree(envOf(map[string]string{"TESTRUN_MIN_FREE": "0.1"})), 1e-9)
	require.InDelta(t, 0.05, minFree(envOf(map[string]string{"TESTRUN_MIN_FREE": "abc"})), 1e-9, "非法值回缺省")
	require.InDelta(t, 0.05, minFree(envOf(map[string]string{"TESTRUN_MIN_FREE": "1.5"})), 1e-9, "越界值回缺省")
}

func TestSplitGoEnvTwo(t *testing.T) {
	gotmpdir, gocache := splitGoEnvTwo("/custom/tmp\n/cache/path\n")
	require.Equal(t, "/custom/tmp", gotmpdir)
	require.Equal(t, "/cache/path", gocache)
	// 空值行与行尾空白
	gotmpdir, gocache = splitGoEnvTwo("\n/cache/path\n")
	require.Empty(t, gotmpdir, "未设的 GOTMPDIR 应为空串")
	require.Equal(t, "/cache/path", gocache)
	// 行数不对整体判失败
	gotmpdir, gocache = splitGoEnvTwo("only-one-line\n")
	require.Empty(t, gotmpdir)
	require.Empty(t, gocache)
	gotmpdir, gocache = splitGoEnvTwo("")
	require.Empty(t, gotmpdir)
	require.Empty(t, gocache)
}

func TestFormatSummary(t *testing.T) {
	gib := uint64(1) << 30
	require.Equal(t,
		"testrun: slots=2 -p=4 mem=16G gocache_free=20.0G(20%) residue=1 testbin=off",
		formatSummary(2, 4, 16*gib, fsSpace{total: 100 * gib, avail: 20 * gib}, true, 1, "off", 0))

	require.Equal(t,
		"testrun: slots=1 -p=8 mem=? gocache_free=? residue=0 testbin=off",
		formatSummary(1, 8, 0, fsSpace{}, false, 0, "off", 0),
		"内存与磁盘未知时以 ? 占位")
}

func TestRunChildExitCodePassthrough(t *testing.T) {
	require.Equal(t, 0, runChild([]string{"go", "version"}), "子进程成功退出码应为 0")
	require.Equal(t, 1, runChild([]string{"false"}), "子进程失败退出码应透传")
	require.Equal(t, 127, runChild([]string{"no-such-command-xyz"}), "命令不存在应返回 127")
}
