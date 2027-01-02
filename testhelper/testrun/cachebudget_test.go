package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGocacheMaxBytes(t *testing.T) {
	gib := int64(1) << 30
	assert.Equal(t, 16*gib, gocacheMaxBytes(envOf(nil)), "缺省 16G")
	assert.Equal(t, int64(0), gocacheMaxBytes(envOf(map[string]string{"TESTRUN_GOCACHE_MAX_GB": "0"})), "0 关闭")
	assert.Equal(t, int64(8.5*float64(gib)), gocacheMaxBytes(envOf(map[string]string{"TESTRUN_GOCACHE_MAX_GB": "8.5"})))
	assert.Equal(t, 16*gib, gocacheMaxBytes(envOf(map[string]string{"TESTRUN_GOCACHE_MAX_GB": "abc"})), "非法回缺省")
	assert.Equal(t, 16*gib, gocacheMaxBytes(envOf(map[string]string{"TESTRUN_GOCACHE_MAX_GB": "-1"})), "负值回缺省")
	assert.Equal(t, 16*gib, gocacheMaxBytes(envOf(map[string]string{"TESTRUN_GOCACHE_MAX_GB": "Inf"})), "+Inf 回缺省（否则 int64 溢出成负预算、删光缓存）")
	assert.Equal(t, 16*gib, gocacheMaxBytes(envOf(map[string]string{"TESTRUN_GOCACHE_MAX_GB": "NaN"})), "NaN 回缺省")
}

func TestCacheStampPath(t *testing.T) {
	// 戳按 GOCACHE 路径区分：切换 GOCACHE 后不沿用别的缓存的体积
	a := cacheStampPath("/slots", "/Users/u/Library/Caches/go-build")
	b := cacheStampPath("/slots", "/tmp/other-gocache")
	assert.Equal(t, a, cacheStampPath("/slots", "/Users/u/Library/Caches/go-build"))
	assert.NotEqual(t, a, b)
	assert.Equal(t, "/slots", filepath.Dir(a))
	assert.Contains(t, filepath.Base(a), cacheStampFile+"-")
}

func TestCacheStampRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", cacheStampFile)
	now := time.Now()
	_, _, ok := readCacheStamp(path)
	assert.False(t, ok, "戳不存在")
	require.NoError(t, writeCacheStamp(path, now, 1234))
	t0, size, ok := readCacheStamp(path)
	require.True(t, ok)
	assert.WithinDuration(t, now, t0, time.Second)
	assert.Equal(t, int64(1234), size)
}

func TestShouldMeasureCache(t *testing.T) {
	now := time.Now()
	assert.True(t, shouldMeasureCache(time.Time{}, false, 0.5, false, now), "戳缺失恒测")
	assert.True(t, shouldMeasureCache(now.Add(-7*time.Hour), true, 0.5, false, now), "戳超 6h 测")
	assert.False(t, shouldMeasureCache(now.Add(-time.Hour), true, 0.5, false, now), "戳新鲜、盘不紧不测")
	assert.True(t, shouldMeasureCache(now.Add(-time.Hour), true, 0.05, false, now), "盘可用比低于 10% 测")
	assert.True(t, shouldMeasureCache(now.Add(-time.Second), true, 0.9, true, now), "--check 恒测")
}

func TestPruneCacheToBudget(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	mk := func(name string, size int, age time.Duration) string {
		p := filepath.Join(dir, "aa", name)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, make([]byte, size), 0o600))
		mod := now.Add(-age)
		require.NoError(t, os.Chtimes(p, mod, mod))
		return p
	}
	old1 := mk("01-d", 100, 2*time.Hour)
	mid := mk("02-d", 100, time.Hour)
	fresh := mk("03-d", 100, 30*time.Minute)
	recent := mk("04-d", 100, 2*time.Minute) // 宽限期内
	index := mk("05-a", 100, 2*time.Hour)    // 索引文件不碰
	require.NoError(t, os.WriteFile(filepath.Join(dir, "trim.txt"), []byte("x"), 0o600))

	// 预算 300B → 目标 225B：删 old1（余 300）再删 mid（余 200 ≤ 225）即停
	removed, freed, after := pruneCacheToBudget(dir, 400, 300, now)
	assert.Equal(t, 2, removed)
	assert.Equal(t, int64(200), freed)
	assert.Equal(t, int64(200), after)
	assert.NoFileExists(t, old1)
	assert.NoFileExists(t, mid)
	assert.FileExists(t, fresh, "够到目标即停，后面的不动")
	assert.FileExists(t, recent)
	assert.FileExists(t, index, "-a 索引交给 Go 自带修剪")
	assert.FileExists(t, filepath.Join(dir, "trim.txt"))

	// 未超预算不动作
	removed, freed, after = pruneCacheToBudget(dir, 200, 1000, now)
	assert.Zero(t, removed)
	assert.Zero(t, freed)
	assert.Equal(t, int64(200), after)
}

func TestPruneCacheToBudgetRespectsGrace(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	p := filepath.Join(dir, "aa", "06-d")
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, make([]byte, 100), 0o600))
	mod := now.Add(-time.Minute)
	require.NoError(t, os.Chtimes(p, mod, mod))
	// 全部在宽限期内：宁可超预算也不删正在写的
	removed, _, after := pruneCacheToBudget(dir, 100, 50, now)
	assert.Zero(t, removed)
	assert.Equal(t, int64(100), after)
	assert.FileExists(t, p)
}

func TestDirSize(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "aa"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "trim.txt"), make([]byte, 10), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "aa", "x-d"), make([]byte, 90), 0o600))
	size, err := dirSize(dir)
	require.NoError(t, err)
	assert.Equal(t, int64(100), size)
	_, err = dirSize(filepath.Join(dir, "missing"))
	assert.Error(t, err)
}

func TestGocacheBudgetCacheDirMissing(t *testing.T) {
	stamp := filepath.Join(t.TempDir(), cacheStampFile)
	size, known := gocacheBudget(filepath.Join(t.TempDir(), "no-such-cache"), stamp, 0.5, true, envOf(nil), time.Now())
	assert.False(t, known, "缓存目录不存在：体积未知")
	assert.Zero(t, size)
	assert.NoFileExists(t, stamp, "未知时不写戳")
}

func TestGocacheBudgetPrunesAndStamps(t *testing.T) {
	dir := t.TempDir()
	stamp := filepath.Join(t.TempDir(), cacheStampFile)
	now := time.Now()
	p := filepath.Join(dir, "aa", "07-d")
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
	require.NoError(t, os.WriteFile(p, make([]byte, 2<<20), 0o600))
	old := now.Add(-time.Hour)
	require.NoError(t, os.Chtimes(p, old, old))

	env := envOf(map[string]string{"TESTRUN_GOCACHE_MAX_GB": "0.001"}) // ≈1MB
	var size int64
	var known bool
	_, stderr := captureStdio(t, func() {
		size, known = gocacheBudget(dir, stamp, 0.5, false, env, now)
	})
	require.True(t, known)
	assert.Equal(t, int64(0), size, "删到 0 仍 ≤ 75% 预算")
	assert.NoFileExists(t, p)
	assert.Contains(t, stderr, "超预算")
	assert.Contains(t, stderr, "修剪 1 个数据文件")
	stampTime, stampSize, ok := readCacheStamp(stamp)
	require.True(t, ok, "修剪后写戳")
	assert.WithinDuration(t, now, stampTime, time.Second)
	assert.Equal(t, int64(0), stampSize)

	// 预算 0 关闭：不测、不打印、不写戳
	stamp2 := filepath.Join(t.TempDir(), cacheStampFile)
	_, stderr = captureStdio(t, func() {
		size, known = gocacheBudget(dir, stamp2, 0.5, false, envOf(map[string]string{"TESTRUN_GOCACHE_MAX_GB": "0"}), now)
	})
	assert.False(t, known)
	assert.NotContains(t, stderr, "GOCACHE")
	assert.NoFileExists(t, stamp2)

	// --check 恒测并打印体积与预算
	_, stderr = captureStdio(t, func() {
		size, known = gocacheBudget(dir, stamp, 0.5, true, envOf(nil), now)
	})
	require.True(t, known)
	assert.Contains(t, stderr, "GOCACHE 体积 0.0G / 预算 16G")
}
