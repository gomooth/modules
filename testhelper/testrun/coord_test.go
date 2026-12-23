package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestComputeP(t *testing.T) {
	gib := uint64(1) << 30
	cases := []struct {
		name   string
		numCPU int
		mem    uint64
		active int
		want   int
	}{
		{"单路全量", 8, 16 * gib, 1, 8},
		{"两路对半", 8, 16 * gib, 2, 4},
		{"三路整除截断", 8, 16 * gib, 3, 2},
		{"四路对半", 8, 16 * gib, 4, 2},
		{"内存受限收基数", 8, 4 * gib, 1, 2},
		{"内存未知取核数", 8, 0, 2, 4},
		{"过饱和保底一", 8, 16 * gib, 9, 1},
		{"内存受限过饱和", 8, 2 * gib, 4, 1},
		{"核数为零保底", 0, 0, 1, 1},
		{"活跃路数为零保底", 8, 16 * gib, 0, 8},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, computeP(c.numCPU, c.mem, c.active),
				"computeP(cpu=%d, mem=%d, active=%d)", c.numCPU, c.mem, c.active)
		})
	}
}

func TestInjectP(t *testing.T) {
	cases := []struct {
		name string
		argv []string
		p    int
		want []string
	}{
		{
			"go test 无 -p 注入",
			[]string{"go", "test", "./...", "-count=1"},
			4,
			[]string{"go", "test", "-p", "4", "./...", "-count=1"},
		},
		{
			"go test 已有等号形式不注入",
			[]string{"go", "test", "-p=2", "./..."},
			4,
			[]string{"go", "test", "-p=2", "./..."},
		},
		{
			"go test 已有分离形式不注入",
			[]string{"go", "test", "-p", "2", "./..."},
			4,
			[]string{"go", "test", "-p", "2", "./..."},
		},
		{
			"go build 无 -p 注入",
			[]string{"go", "build", "./..."},
			4,
			[]string{"go", "build", "-p", "4", "./..."},
		},
		{
			"go vet 无 -p 注入",
			[]string{"go", "vet", "./..."},
			2,
			[]string{"go", "vet", "-p", "2", "./..."},
		},
		{
			"go build 已有 -p 不注入",
			[]string{"go", "build", "-p", "2", "./..."},
			4,
			[]string{"go", "build", "-p", "2", "./..."},
		},
		{
			"go vet 已有 -p 不注入",
			[]string{"go", "vet", "-p", "2", "./..."},
			4,
			[]string{"go", "vet", "-p", "2", "./..."},
		},
		{
			"非编译类 go 子命令不注入（mod tidy）",
			[]string{"go", "mod", "tidy"},
			4,
			[]string{"go", "mod", "tidy"},
		},
		{
			"非编译类 go 子命令不注入（run）",
			[]string{"go", "run", "./cmd/x"},
			4,
			[]string{"go", "run", "./cmd/x"},
		},
		{
			"非 go 命令不注入",
			[]string{"echo", "hello"},
			4,
			[]string{"echo", "hello"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, injectP(c.argv, c.p))
		})
	}
}

func TestCountSlotsHealsDeadPid(t *testing.T) {
	dir := t.TempDir()
	// 假 pid：系统里几乎不可能存在
	fake := filepath.Join(dir, "999999")
	require.NoError(t, os.MkdirAll(fake, 0o700))
	self := filepath.Join(dir, strconv.Itoa(os.Getpid()))
	require.NoError(t, os.MkdirAll(self, 0o700))

	require.Equal(t, 1, countSlots(dir, time.Now()), "假 pid 应被自愈剔除")

	_, err := os.Stat(fake)
	require.True(t, os.IsNotExist(err), "失效槽位目录未被自愈删除")
}

func TestCountSlotsRemovesStaleEntry(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, strconv.Itoa(os.Getpid()))
	require.NoError(t, os.MkdirAll(stale, 0o700))
	old := time.Now().Add(-3 * time.Hour)
	require.NoError(t, os.Chtimes(stale, old, old))

	// pid 仍存活但目录超龄：防 pid 复用，按遗留清理，不计入活跃路数
	require.Equal(t, 0, countSlots(dir, time.Now()), "超龄槽位应被清理")

	_, err := os.Stat(stale)
	require.True(t, os.IsNotExist(err), "超龄槽位目录未被清理")
}

func TestRegisterAndReleaseSlot(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, registerSlot(dir, []string{"go", "test", "./..."}))

	slot := filepath.Join(dir, strconv.Itoa(os.Getpid()))
	for _, name := range []string{"cmdline", "cwd", "started"} {
		_, err := os.Stat(filepath.Join(slot, name))
		require.NoError(t, err, "诊断文件 %s 缺失", name)
	}
	require.Equal(t, 1, countSlots(dir, time.Now()), "登记后应计入本进程")

	// 登记先于注入：cmdline 落最终命令（含 -p）便于诊断
	recordSlotCmdline(dir, []string{"go", "test", "-p", "4", "./..."})
	raw, err := os.ReadFile(filepath.Join(slot, "cmdline"))
	require.NoError(t, err)
	require.Equal(t, "go\x00test\x00-p\x004\x00./...\n", string(raw), "cmdline 应记录注入后的 argv")

	releaseSlot(dir)
	_, err = os.Stat(slot)
	require.True(t, os.IsNotExist(err), "注销后槽位目录应删除")
}

func TestSlotDirPath(t *testing.T) {
	require.Equal(t, "/tmp/custom-slots",
		slotDirPath(envOf(map[string]string{"TESTRUN_SLOTS_DIR": "/tmp/custom-slots"})))

	got := slotDirPath(envOf(nil))
	require.True(t, strings.HasPrefix(got, os.TempDir()), "缺省槽位路径应落在临时目录: %s", got)
	require.Contains(t, got, "qst-testrun-", "缺省槽位路径不合约定: %s", got)
}
