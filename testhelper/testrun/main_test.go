package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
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

func TestResidueWindow(t *testing.T) {
	require.Equal(t, 2*time.Hour, residueWindow(true, envOf(nil)), "有 go 进程维持 2h")
	require.Equal(t, 5*time.Hour, residueWindow(true, envOf(map[string]string{"TESTRUN_RESIDUE_HOURS": "5"})), "忙时尊重显式值")
	require.Equal(t, time.Minute, residueWindow(false, envOf(nil)), "无 go 进程放宽到 1 分钟")
	require.Equal(t, time.Minute, residueWindow(false, envOf(map[string]string{"TESTRUN_RESIDUE_HOURS": "5"})), "闲时显式值也不超过 1 分钟")
	require.Equal(t, time.Duration(0), residueWindow(false, envOf(map[string]string{"TESTRUN_RESIDUE_HOURS": "0"})), "显式关闭仍关闭")
}

func TestFormatResidueLine(t *testing.T) {
	// 残留行带本次判定窗口：忙态的「0 个」是 2h 线内没有，闲态是 1 分钟内没有——两态意图不同
	assert.Equal(t, "testrun: 编译残留 2 个共 1.5G（窗口 2h）",
		formatResidueLine(2, int64(1.5*float64(1<<30)), 2*time.Hour))
	assert.Equal(t, "testrun: 编译残留 0 个共 0.0G（窗口 1m）",
		formatResidueLine(0, 0, time.Minute))
	assert.Equal(t, "testrun: 编译残留 1 个共 0.0G（窗口 0s）",
		formatResidueLine(1, 0, 0), "显式关闭时窗口为 0，如实打印")
}

func TestRunClean(t *testing.T) {
	// 副作用圈进临时目录：测试二进制缓存显式指向 TempDir，TMPDIR 指向另一个 TempDir（残留夹具）
	bin := t.TempDir()
	t.Setenv("TESTRUN_TESTBIN_DIR", bin)
	require.NoError(t, os.MkdirAll(filepath.Join(bin, "r0"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "r0", "a.test"), []byte("x"), 0o600))
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	residue := filepath.Join(tmp, "go-build999")
	require.NoError(t, os.MkdirAll(residue, 0o700))
	// 残留夹具回拨到 1 分钟前：--clean 保留近 1 分钟内有动静的目录（go run 父进程的 $WORK）
	old := time.Now().Add(-3 * time.Hour)
	require.NoError(t, os.Chtimes(residue, old, old))

	// 有 go 进程：testbin 照清、残留不动、打印原因、退出 0
	var code int
	_, stderr := captureStdio(t, func() { code = runClean(true) })
	require.Equal(t, 0, code)
	assert.Contains(t, stderr, "跳过编译残留清理")
	assert.NoFileExists(t, filepath.Join(bin, "r0", "a.test"), "testbin 不受守卫影响")
	assert.DirExists(t, residue, "守卫不成立时残留不动")

	// 无 go 进程：残留一并清
	_, stderr = captureStdio(t, func() { code = runClean(false) })
	require.Equal(t, 0, code)
	assert.Contains(t, stderr, "清理编译残留 1 个")
	assert.NoDirExists(t, residue)
}

func TestMinFree(t *testing.T) {
	require.InDelta(t, 0.05, minFree(envOf(nil)), 1e-9, "缺省 0.05")
	require.InDelta(t, 0.1, minFree(envOf(map[string]string{"TESTRUN_MIN_FREE": "0.1"})), 1e-9)
	require.InDelta(t, 0.05, minFree(envOf(map[string]string{"TESTRUN_MIN_FREE": "abc"})), 1e-9, "非法值回缺省")
	require.InDelta(t, 0.05, minFree(envOf(map[string]string{"TESTRUN_MIN_FREE": "1.5"})), 1e-9, "越界值回缺省")
}

func TestSplitGoEnvThree(t *testing.T) {
	gotmpdir, gocache, goflags := splitGoEnvThree("/custom/tmp\n/cache/path\n-trimpath\n")
	require.Equal(t, "/custom/tmp", gotmpdir)
	require.Equal(t, "/cache/path", gocache)
	require.Equal(t, "-trimpath", goflags)
	// 未设项为空串
	_, gocache, goflags = splitGoEnvThree("\n/cache/path\n\n")
	require.Equal(t, "/cache/path", gocache)
	require.Empty(t, goflags)
	// 行数不对整体判失败
	gotmpdir, gocache, goflags = splitGoEnvThree("only-one-line\n")
	require.Empty(t, gotmpdir)
	require.Empty(t, gocache)
	require.Empty(t, goflags)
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
