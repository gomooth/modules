package main

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// cacheOldAge GOCACHE 内普通文件的旧文件线：Go 命中缓存时每小时至多触碰一次 mtime，
// 超过该线近似为不再使用
const cacheOldAge = 48 * time.Hour

// parseMeminfo 解析 /proc/meminfo 的 MemTotal 行，返回字节计的内存总量；缺失或非法返回 0
func parseMeminfo(data []byte) uint64 {
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(line, "MemTotal:"))
		if len(fields) == 0 {
			return 0
		}
		kb, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return 0
		}
		return kb * 1024
	}
	return 0
}

// parseCgroupLimit 解析 cgroup memory.max / memory.limit_in_bytes 内容：
// "max" 与哨兵级大数视为不限制返回 0，其余返回字节计的限额
func parseCgroupLimit(data []byte) uint64 {
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "max" {
		return 0
	}
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || v >= 1<<60 {
		return 0
	}
	return v
}

// fsSpace 一个文件系统的容量快照
type fsSpace struct {
	total uint64
	avail uint64
}

// freeRatio 可用字节占比；总量未知返回 1（不视为紧张）
func freeRatio(s fsSpace) float64 {
	if s.total == 0 {
		return 1
	}
	return float64(s.avail) / float64(s.total)
}

// shouldCleanCache 可用比低于阈值即视为该盘紧张
func shouldCleanCache(ratio, minFree float64) bool {
	return ratio < minFree
}

// isResidue 判定 go-build* 目录能否删除：目录自身 mtime 超龄是第一道门（近期有动静的
// 目录可能正在使用，不进入内部核查），再以内部最新文件 mtime 复核仍超龄才判残留。
// maxAge<=0 表示判定关闭。
func isResidue(dirMod, newest, now time.Time, maxAge time.Duration) bool {
	if !residueNeedsWalk(dirMod, now, maxAge) {
		return false
	}
	return now.Sub(newest) > maxAge
}

// residueNeedsWalk 目录自身 mtime 已超龄才值得进入内部复核
func residueNeedsWalk(dirMod, now time.Time, maxAge time.Duration) bool {
	return maxAge > 0 && now.Sub(dirMod) > maxAge
}

// newestModTime 取 root 子树内最新 mtime；空目录或遍历失败回退 fallback（即目录自身 mtime）
func newestModTime(root string, fallback time.Time) time.Time {
	newest := fallback
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		return nil
	})
	return newest
}

// listGoBuildDirs root 下名为 go-build* 的目录；root 读不到返回 nil
func listGoBuildDirs(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var dirs []string
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "go-build") {
			continue
		}
		dirs = append(dirs, filepath.Join(root, entry.Name()))
	}
	return dirs
}

// residueCandidates 窗口内可判为残留的 go-build* 目录：目录自身 mtime 超龄才进入内部复核
// （近期有动静的可能正在使用，不进入），内部最新文件 mtime 仍超龄才算。maxAge<=0 关闭。
func residueCandidates(root string, maxAge time.Duration, now time.Time) []string {
	if maxAge <= 0 {
		return nil
	}
	var out []string
	for _, path := range listGoBuildDirs(root) {
		info, err := os.Stat(path)
		if err != nil || !residueNeedsWalk(info.ModTime(), now, maxAge) {
			continue
		}
		if !isResidue(info.ModTime(), newestModTime(path, info.ModTime()), now, maxAge) {
			continue
		}
		out = append(out, path)
	}
	return out
}

// cleanResidue 清理编译临时目录（go-build*）里超龄的残留，返回清理数。
// 目录自身近期有动静的不进入内部核查，避免误删正在使用的编译现场。
func cleanResidue(root string, maxAge time.Duration, now time.Time) int {
	removed := 0
	for _, path := range residueCandidates(root, maxAge, now) {
		if err := os.RemoveAll(path); err != nil {
			continue
		}
		removed++
		fmt.Fprintf(os.Stderr, "testrun: 清理编译残留 %s\n", path)
	}
	return removed
}

// cleanResidueAll --clean 的残留清扫：不受常规超龄线约束，但近 idleResidueAge 内有动静的目录
// 仍保留——本进程经 go run 启动，父 go 进程的 $WORK 正在使用（进程名是祖先、守卫不报忙，
// 只能靠目录动静甄别），刚起手的并发编译同理。返回清理数
func cleanResidueAll(root string, now time.Time) int {
	return cleanResidue(root, idleResidueAge, now)
}

// residueStats 窗口内可清的残留个数与体积（供 --check 打印）
func residueStats(root string, maxAge time.Duration, now time.Time) (int, int64) {
	count, bytes := 0, int64(0)
	for _, path := range residueCandidates(root, maxAge, now) {
		size, err := dirSize(path)
		if err != nil {
			continue
		}
		count++
		bytes += size
	}
	return count, bytes
}

// dirSize 递归统计 root 内普通文件总字节；root 不可达报错
func dirSize(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	})
	return total, err
}

// diskReport 双盘体检结果
type diskReport struct {
	cacheSpace   fsSpace
	cacheKnown   bool
	tmpSpace     fsSpace
	tmpKnown     bool
	freedBytes   int64
	cacheCleaned bool
}

// diskHygiene 磁盘卫生：GOCACHE 与临时目录分别看所在文件系统的余量。
// GOCACHE 所在盘紧张先删超龄缓存文件，复测仍紧张再清整缓存（代价是下次冷编译）；
// 临时目录所在盘紧张不做缓存动作（缓存不在那盘），其卫生由 cleanResidue 负责。
func diskHygiene(cacheDir, tmpDir string, minFree float64, now time.Time, verbose bool) diskReport {
	var report diskReport
	report.cacheSpace, report.cacheKnown = diskSpace(cacheDir)
	report.tmpSpace, report.tmpKnown = diskSpace(tmpDir)
	if verbose {
		if report.cacheKnown {
			fmt.Fprintf(os.Stderr, "testrun: GOCACHE 盘余量 %.1fG/%.1fG (%.0f%%)\n",
				float64(report.cacheSpace.avail)/(1<<30), float64(report.cacheSpace.total)/(1<<30),
				freeRatio(report.cacheSpace)*100)
		}
		if report.tmpKnown {
			fmt.Fprintf(os.Stderr, "testrun: 临时目录盘余量 %.1fG/%.1fG (%.0f%%)\n",
				float64(report.tmpSpace.avail)/(1<<30), float64(report.tmpSpace.total)/(1<<30),
				freeRatio(report.tmpSpace)*100)
		}
	}
	if !report.cacheKnown || !shouldCleanCache(freeRatio(report.cacheSpace), minFree) {
		return report
	}
	// 缓存回收慢且破坏性大：动作与代价说明不随 -v 静音，go clean 失败也不吞
	freed, files := cleanCacheOldFiles(cacheDir, cacheOldAge, now)
	report.freedBytes = freed
	fmt.Fprintf(os.Stderr, "testrun: 删除 %d 个超龄缓存文件，回收 %.1fG\n", files, float64(freed)/(1<<30))
	report.cacheSpace, report.cacheKnown = diskSpace(cacheDir)
	if !report.cacheKnown || !shouldCleanCache(freeRatio(report.cacheSpace), minFree) {
		return report
	}
	fmt.Fprintln(os.Stderr, "testrun: 缓存盘仍紧张，执行 go clean -cache（下一次为冷编译，需数分钟）")
	if err := goCleanCache(); err != nil {
		fmt.Fprintf(os.Stderr, "testrun: go clean -cache 失败: %v\n", err)
	} else {
		report.cacheCleaned = true
	}
	report.cacheSpace, report.cacheKnown = diskSpace(cacheDir)
	return report
}

// goCleanCache 清整整个 GOCACHE
func goCleanCache() error {
	cmd := exec.Command("go", "clean", "-cache")
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// cleanCacheOldFiles 删除 root 内 mtime 超龄的普通文件，返回回收字节数与文件数
func cleanCacheOldFiles(root string, maxAge time.Duration, now time.Time) (int64, int) {
	var freed int64
	var files int
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if now.Sub(info.ModTime()) <= maxAge {
			return nil
		}
		size := info.Size()
		if err := os.Remove(path); err != nil {
			return nil
		}
		freed += size
		files++
		return nil
	})
	return freed, files
}
