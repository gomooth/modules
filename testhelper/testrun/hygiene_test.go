package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseMeminfo(t *testing.T) {
	cases := []struct {
		name string
		data string
		want uint64
	}{
		{"标准 MemTotal 行", "MemTotal:       16384000 kB\nMemFree:         1000 kB\n", 16384000 * 1024},
		{"紧凑空格", "MemTotal:  2048 kB\n", 2048 * 1024},
		{"无 kB 单位取首段", "MemTotal: 4096\n", 4096 * 1024},
		{"无 MemTotal 行", "SwapTotal: 0 kB\n", 0},
		{"空输入", "", 0},
		{"非数字", "MemTotal: abc kB\n", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, parseMeminfo([]byte(c.data)))
		})
	}
}

func TestParseCgroupLimit(t *testing.T) {
	cases := []struct {
		name string
		data string
		want uint64
	}{
		{"max 不限制", "max\n", 0},
		{"数值限额", "4294967296\n", 4294967296},
		{"v1 无限额哨兵按不限制", "9223372036854771712\n", 0},
		{"空输入", "\n", 0},
		{"非数字", "abc\n", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, parseCgroupLimit([]byte(c.data)))
		})
	}
}

func TestShouldCleanCache(t *testing.T) {
	require.True(t, shouldCleanCache(0.04, 0.05), "低于阈值应触发")
	require.False(t, shouldCleanCache(0.06, 0.05), "高于阈值不触发")
	require.False(t, shouldCleanCache(0.05, 0.05), "持平阈值不触发")
}

func TestIsResidue(t *testing.T) {
	now := time.Unix(1800000000, 0)
	old := now.Add(-3 * time.Hour)
	recent := now.Add(-10 * time.Minute)
	cases := []struct {
		name        string
		dirMod      time.Time
		newestFile  time.Time
		maxAge      time.Duration
		wantResidue bool
	}{
		{"目录旧内部也旧判残留", old, old, 2 * time.Hour, true},
		{"目录旧但内部有新动静保留", old, recent, 2 * time.Hour, false},
		{"目录新不判残留", recent, recent, 2 * time.Hour, false},
		{"阈值关闭不判残留", old, old, 0, false},
		{"阈值负值不判残留", old, old, -time.Hour, false},
		{"刚过阈值线判残留", now.Add(-2*time.Hour - time.Minute), now.Add(-2*time.Hour - time.Minute), 2 * time.Hour, true},
		{"未到阈值线不判残留", now.Add(-2*time.Hour + time.Minute), now.Add(-2*time.Hour + time.Minute), 2 * time.Hour, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.wantResidue, isResidue(c.dirMod, c.newestFile, now, c.maxAge))
			require.Equal(t, c.dirMod.Before(now.Add(-c.maxAge)) && c.maxAge > 0,
				residueNeedsWalk(c.dirMod, now, c.maxAge),
				"需要内部复核的门与判定前半段应一致")
		})
	}
}

func TestCleanResidueRemovesOnlyAgedDirs(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-3 * time.Hour)
	fresh := now.Add(-5 * time.Minute)

	mk := func(name string, mod time.Time, innerFile string, innerMod time.Time) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(path, 0o700))
		if innerFile != "" {
			require.NoError(t, os.WriteFile(filepath.Join(path, innerFile), []byte("x"), 0o600))
			require.NoError(t, os.Chtimes(filepath.Join(path, innerFile), innerMod, innerMod))
		}
		require.NoError(t, os.Chtimes(path, mod, mod))
		return path
	}

	agedAll := mk("go-build111", old, "stale.txt", old)        // 全旧：删
	liveRecent := mk("go-build222", fresh, "fresh.txt", fresh) // 全新：留
	agedButBusy := mk("go-build333", old, "recent.txt", fresh) // 目录旧、内部新：留
	notGoBuild := mk("other-dir", old, "", time.Time{})        // 非 go-build 前缀：不碰
	require.NoError(t, os.Chtimes(notGoBuild, old, old))

	removed := cleanResidue(dir, 2*time.Hour, now)
	require.Equal(t, 1, removed, "只应清理全旧的一个")

	_, err := os.Stat(agedAll)
	require.True(t, os.IsNotExist(err), "超龄残留目录应删除")
	_, err = os.Stat(liveRecent)
	require.NoError(t, err, "近期目录应保留")
	_, err = os.Stat(agedButBusy)
	require.NoError(t, err, "目录旧但内部有新动静的应保留")
	_, err = os.Stat(notGoBuild)
	require.NoError(t, err, "非 go-build 前缀的目录不应触碰")

	require.Equal(t, 0, cleanResidue(dir, 0, now), "阈值关闭应不清理")
}

func TestNewestModTimeFallsBackOnEmptyDir(t *testing.T) {
	dir := t.TempDir()
	info, err := os.Stat(dir)
	require.NoError(t, err)
	// 空目录：遍历只见目录自身，取回 fallback（即调用方传入的目录 mtime）
	require.Equal(t, info.ModTime(), newestModTime(dir, info.ModTime()))

	inner := filepath.Join(dir, "nested")
	require.NoError(t, os.MkdirAll(inner, 0o700))
	mark := time.Now().Add(-2 * time.Minute)
	require.NoError(t, os.WriteFile(filepath.Join(inner, "f.txt"), []byte("x"), 0o600))
	// 写文件会刷新沿途目录 mtime，全部显式回拨后断言才稳定
	old := time.Now().Add(-3 * time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(inner, "f.txt"), mark, mark))
	require.NoError(t, os.Chtimes(inner, old, old))
	require.NoError(t, os.Chtimes(dir, old, old))
	require.WithinDuration(t, mark, newestModTime(dir, old), time.Second,
		"应取子树内最新文件 mtime")
}

func TestCleanCacheOldFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-3 * time.Hour)
	fresh := now.Add(-5 * time.Minute)

	aged := filepath.Join(dir, "aged.txt")
	require.NoError(t, os.WriteFile(aged, make([]byte, 100), 0o600))
	require.NoError(t, os.Chtimes(aged, old, old))
	recent := filepath.Join(dir, "recent.txt")
	require.NoError(t, os.WriteFile(recent, make([]byte, 50), 0o600))
	require.NoError(t, os.Chtimes(recent, fresh, fresh))
	nestedDir := filepath.Join(dir, "sub")
	require.NoError(t, os.MkdirAll(nestedDir, 0o700))
	nested := filepath.Join(nestedDir, "nested.txt")
	require.NoError(t, os.WriteFile(nested, make([]byte, 200), 0o600))
	require.NoError(t, os.Chtimes(nested, old, old))

	freed, files := cleanCacheOldFiles(dir, 2*time.Hour, now)
	require.Equal(t, int64(300), freed, "回收字节数应只含超龄文件")
	require.Equal(t, 2, files, "应只删两个超龄文件")

	_, err := os.Stat(aged)
	require.True(t, os.IsNotExist(err), "超龄文件应删除")
	_, err = os.Stat(nested)
	require.True(t, os.IsNotExist(err), "子目录超龄文件应删除")
	_, err = os.Stat(recent)
	require.NoError(t, err, "近期文件应保留")
}

func TestCleanResidueAll(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	mk := func(name string, mod time.Time, innerMod time.Time) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(p, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(p, "b001"), []byte("x"), 0o600))
		require.NoError(t, os.Chtimes(filepath.Join(p, "b001"), innerMod, innerMod))
		require.NoError(t, os.Chtimes(p, mod, mod))
		return p
	}
	// 2 小时常规线之外才算残留的目录，这里 3 分钟即清：--clean 不受常规超龄线约束
	old := mk("go-build111", now.Add(-3*time.Minute), now.Add(-3*time.Minute))
	// 近 1 分钟内有动静的保留：go run 父进程的 $WORK、刚起手的并发编译
	fresh := mk("go-build222", now.Add(-5*time.Second), now.Add(-5*time.Second))
	other := mk("other-dir", now.Add(-3*time.Hour), now.Add(-3*time.Hour))

	assert.Equal(t, 1, cleanResidueAll(dir, now), "超 1 分钟的全清、1 分钟内的保留")
	assert.NoDirExists(t, old)
	assert.DirExists(t, fresh, "近 1 分钟内有动静的目录保留")
	assert.DirExists(t, other, "非 go-build 前缀不碰")
	assert.Equal(t, 0, cleanResidueAll(filepath.Join(dir, "no-such"), now), "目录不存在返回 0")
}

func TestResidueStats(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-3 * time.Hour)
	fresh := now.Add(-5 * time.Minute)
	mk := func(name string, mod time.Time, size int) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(p, 0o700))
		// 内部文件 mtime 一并回拨：isResidue 以内部最新文件复核
		require.NoError(t, os.WriteFile(filepath.Join(p, "b001"), make([]byte, size), 0o600))
		require.NoError(t, os.Chtimes(filepath.Join(p, "b001"), mod, mod))
		require.NoError(t, os.Chtimes(p, mod, mod))
		return p
	}
	mk("go-build111", old, 100)
	mk("go-build222", old, 50)
	mk("go-build333", fresh, 999)

	count, bytes := residueStats(dir, 2*time.Hour, now)
	assert.Equal(t, 2, count)
	assert.Equal(t, int64(150), bytes, "体积只算窗口内的残留")
	count, _ = residueStats(dir, 0, now)
	assert.Equal(t, 0, count, "关闭时为 0")
}

func TestFreeRatio(t *testing.T) {
	require.InDelta(t, 0.25, freeRatio(fsSpace{total: 400, avail: 100}), 1e-9)
	require.Equal(t, float64(1), freeRatio(fsSpace{}), "总量未知不视为紧张")
}
