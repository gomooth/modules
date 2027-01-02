package main

import (
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// defaultGocacheMaxGB GOCACHE 体积预算缺省值（GB）
	defaultGocacheMaxGB = 16.0
	// gocacheKeepRatio 修剪目标：预算的这一比例
	gocacheKeepRatio = 0.75
	// gocacheGraceAge 近期触碰过的数据文件不删（并发路正在写）
	gocacheGraceAge = 10 * time.Minute
	// gocacheMeasureInterval 体积测量最小间隔（测量要遍历数十万文件）
	gocacheMeasureInterval = 6 * time.Hour
	// gocacheMeasureFreeRatio GOCACHE 所在盘可用比低于它时无视间隔立即测量
	gocacheMeasureFreeRatio = 0.10
	// cacheStampFile 上次测量时刻与体积的戳文件（落槽位目录）
	cacheStampFile = "gocache-size"
)

// gocacheMaxBytes TESTRUN_GOCACHE_MAX_GB（GB 浮点）；0 关闭，非法、负值或非有限值（Inf/NaN）回缺省
func gocacheMaxBytes(getenv func(string) string) int64 {
	v := defaultGocacheMaxGB
	if raw := getenv("TESTRUN_GOCACHE_MAX_GB"); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed >= 0 && !math.IsInf(parsed, 0) && !math.IsNaN(parsed) {
			v = parsed
		}
	}
	return int64(v * float64(uint64(1)<<30))
}

// cacheStampPath 戳文件路径：落槽位目录、按 GOCACHE 路径哈希区分——切换 GOCACHE 后
// 不沿用别的缓存的体积
func cacheStampPath(slotDir, cacheDir string) string {
	return filepath.Join(slotDir, cacheStampFile+"-"+hash8(cacheDir))
}

// readCacheStamp 读戳文件：内容 `<unix 秒> <字节>`；不存在或解析失败 ok=false
func readCacheStamp(path string) (t time.Time, size int64, ok bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}, 0, false
	}
	fields := strings.Fields(string(raw))
	if len(fields) != 2 {
		return time.Time{}, 0, false
	}
	secs, err1 := strconv.ParseInt(fields[0], 10, 64)
	bytes, err2 := strconv.ParseInt(fields[1], 10, 64)
	if err1 != nil || err2 != nil {
		return time.Time{}, 0, false
	}
	return time.Unix(secs, 0), bytes, true
}

// writeCacheStamp 写戳文件（父目录按需创建）
func writeCacheStamp(path string, now time.Time, size int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strconv.FormatInt(now.Unix(), 10)+" "+strconv.FormatInt(size, 10)+"\n"), 0o600)
}

// shouldMeasureCache 是否测量体积：--check 恒测；戳缺失、戳超过测量间隔、盘可用比过低时测
func shouldMeasureCache(stamp time.Time, stampOK bool, free float64, check bool, now time.Time) bool {
	return check || !stampOK || now.Sub(stamp) > gocacheMeasureInterval || free < gocacheMeasureFreeRatio
}

// cacheDataFile 一个待修剪候选：GOCACHE 条目的 -d 数据文件
type cacheDataFile struct {
	path  string
	size  int64
	mtime time.Time
}

// pruneCacheToBudget 按预算修剪：只看两位 hex 子目录下的 -d 数据文件（-a 索引极小、交给 Go 自带
// 修剪，悬空索引是无害 miss），按 mtime 从旧到新删直到总体积 ≤ 预算 × 75%；近 gocacheGraceAge
// 触碰过的（并发路正在写）不删。未超预算不动作。返回 (删除数, 回收字节, 修剪后体积)。
func pruneCacheToBudget(cacheDir string, total, budget int64, now time.Time) (removed int, freed, after int64) {
	after = total
	if total <= budget {
		return 0, 0, after
	}
	target := int64(float64(budget) * gocacheKeepRatio)
	var files []cacheDataFile
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return 0, 0, after
	}
	for _, e := range entries {
		if !e.IsDir() || !isHexPair(e.Name()) {
			continue
		}
		_ = filepath.WalkDir(filepath.Join(cacheDir, e.Name()), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), "-d") {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			files = append(files, cacheDataFile{path: path, size: info.Size(), mtime: info.ModTime()})
			return nil
		})
	}
	slices.SortFunc(files, func(a, b cacheDataFile) int {
		return a.mtime.Compare(b.mtime)
	})
	for _, f := range files {
		if now.Sub(f.mtime) < gocacheGraceAge {
			break // 升序：后面的更新鲜
		}
		if err := os.Remove(f.path); err != nil {
			continue
		}
		removed++
		freed += f.size
		after -= f.size
		if after <= target {
			break
		}
	}
	return removed, freed, after
}

// isHexPair GOCACHE 子目录名：恰两位小写 hex
func isHexPair(name string) bool {
	if len(name) != 2 {
		return false
	}
	for _, c := range name {
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
		if !isHex {
			return false
		}
	}
	return true
}

// gocacheBudget GOCACHE 预算式修剪：预算 0 关闭；按 shouldMeasureCache 门控测量体积（戳落槽位目录）；
// 超预算按最久未用删 -d 数据文件到预算的 75%；--check 恒测并打印体积。
// 返回 (体积, 是否已知)；目录不可读视为未知、不修剪。
func gocacheBudget(cacheDir, stampPath string, free float64, check bool, getenv func(string) string, now time.Time) (int64, bool) {
	budget := gocacheMaxBytes(getenv)
	if budget == 0 {
		return 0, false
	}
	stampAt, stampSize, stampOK := readCacheStamp(stampPath)
	if !shouldMeasureCache(stampAt, stampOK, free, check, now) {
		return stampSize, stampOK
	}
	size, err := dirSize(cacheDir)
	if err != nil {
		return 0, false
	}
	if size > budget {
		removed, freed, after := pruneCacheToBudget(cacheDir, size, budget, now)
		fmt.Fprintf(os.Stderr, "testrun: GOCACHE 超预算（%.1fG > %.3gG），修剪 %d 个数据文件回收 %.1fG\n",
			float64(size)/(1<<30), float64(budget)/(1<<30), removed, float64(freed)/(1<<30))
		size = after
	}
	_ = writeCacheStamp(stampPath, now, size)
	if check {
		fmt.Fprintf(os.Stderr, "testrun: GOCACHE 体积 %.1fG / 预算 %.3gG\n", float64(size)/(1<<30), float64(budget)/(1<<30))
	}
	return size, true
}
