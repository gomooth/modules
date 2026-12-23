package testhelper

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"
)

// BuildServer 稳定产物复用机制的单测：真实 go build（全量档专用，短档跳过）。
// 覆盖四个面：两次调用副本路径不同且稳定产物不再重链、稳定产物被外部清理后
// 重建、锁被活进程占住超时后降级独立构建、并行调用经锁互斥都成功。

// fileHash 返回文件内容的 sha256 hex，供副本内容一致性断言。
func fileHash(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读文件失败 %s: %v", path, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// TestBuildServerStableArtifact 两次 BuildServer：副本路径不同（exec 永远用
// 用例私有副本）、第二次未再调 go build（构建计数不涨为主断言；稳定产物
// mtime 不变为辅断言——go build 命中也会 Chtimes 目标，本进程计数不动而
// mtime 变只可能是并发测试进程的同内容重建，让位不判红）、副本内容哈希一致。
func TestBuildServerStableArtifact(t *testing.T) {
	if testing.Short() {
		t.Skip("全量档专用（真实 go build 链接）")
	}
	root, err := FindProjectRoot()
	if err != nil {
		t.Fatalf("定位项目根失败: %v", err)
	}
	stable := stableServerArtifactPath(root)

	var copy1, hash1 string
	t.Run("首次构建", func(t *testing.T) {
		copy1 = BuildServer(t)
		// 副本落在子测试私有 TempDir，随子测试结束即清理——内容哈希当场取
		hash1 = fileHash(t, copy1)
	})
	st1, err := os.Stat(stable)
	if err != nil {
		t.Fatalf("稳定产物应已落盘 %s: %v", stable, err)
	}
	builtAfterFirst := buildInvocations.Load()

	var copy2, hash2 string
	t.Run("复用", func(t *testing.T) {
		copy2 = BuildServer(t)
		hash2 = fileHash(t, copy2)
	})
	if buildInvocations.Load() != builtAfterFirst {
		t.Fatalf("第二次 BuildServer 不应再调 go build：构建计数 %d → %d", builtAfterFirst, buildInvocations.Load())
	}
	if copy1 == copy2 {
		t.Fatalf("两次副本路径应不同（各自用例私有临时目录），实际相同: %s", copy1)
	}
	st2, err := os.Stat(stable)
	if err != nil {
		t.Fatalf("稳定产物应仍在 %s: %v", stable, err)
	}
	if !st2.ModTime().Equal(st1.ModTime()) {
		if hash1 != hash2 {
			t.Fatalf("稳定产物 mtime 变了且副本内容不一致，而本进程构建计数未涨（%d）——稳定产物被异常覆盖", builtAfterFirst)
		}
		t.Logf("稳定产物 mtime 被并发测试进程的同内容重建更新（辅断言让位）: %v → %v", st1.ModTime(), st2.ModTime())
	}
	if hash1 != hash2 {
		t.Fatalf("两次副本内容哈希应一致: %s vs %s", copy1, copy2)
	}
}

// TestBuildServerRebuildAfterRemove 稳定产物被外部清理（如 $TMPDIR 清理）后
// 再调应重建成功，用例副本照常存在且可执行。
func TestBuildServerRebuildAfterRemove(t *testing.T) {
	if testing.Short() {
		t.Skip("全量档专用（真实 go build 链接）")
	}
	root, err := FindProjectRoot()
	if err != nil {
		t.Fatalf("定位项目根失败: %v", err)
	}
	stable := stableServerArtifactPath(root)

	t.Run("首次构建", func(t *testing.T) {
		BuildServer(t)
	})
	// 删稳定产物前先取构建锁再删：与并发测试进程持锁中的 stat→open 窗口互斥
	// （锁外删除可能正撞上他人 copy/重建的半截产物）；删完立即释放，重建照常
	// 自取锁
	lockDir := stable + ".lock"
	if !acquireBuildLock(lockDir) {
		t.Fatalf("获取构建锁失败（并发测试进程长时间持锁？）: %s", lockDir)
	}
	removeErr := os.Remove(stable)
	_ = os.RemoveAll(lockDir)
	if removeErr != nil {
		t.Fatalf("删除稳定产物失败 %s: %v", stable, removeErr)
	}

	var again string
	t.Run("删除后重建", func(t *testing.T) {
		again = BuildServer(t)
		// 副本随子测试 TempDir 清理，存在性/可执行位当场断言
		st, err := os.Stat(again)
		if err != nil || st.Mode()&0o111 == 0 {
			t.Fatalf("重建后的用例副本应存在且可执行 %s: %v", again, err)
		}
	})
	if again == "" {
		t.Fatalf("删除后重建子测试未返回副本路径")
	}
	if _, err := os.Stat(stable); err != nil {
		t.Fatalf("删除后再次构建应重建稳定产物 %s: %v", stable, err)
	}
}

// TestBuildServerLockTimeoutDegrade 锁被活进程占住（手工建锁目录并写入本进程
// pid——本进程必然存活，死锁自愈不触发）且缩短 buildLockTimeout → 自旋到
// 超时走降级：返回路径不在稳定目录、产物可执行（真跑 -version 验证）。
func TestBuildServerLockTimeoutDegrade(t *testing.T) {
	if testing.Short() {
		t.Skip("全量档专用（真实 go build 链接）")
	}
	root, err := FindProjectRoot()
	if err != nil {
		t.Fatalf("定位项目根失败: %v", err)
	}
	stable := stableServerArtifactPath(root)
	lockDir := stable + ".lock"
	if err := os.Mkdir(lockDir, 0o755); err != nil {
		t.Fatalf("手工建锁目录失败（存在未清残留锁？）: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(lockDir) })
	if err := os.WriteFile(filepath.Join(lockDir, "pid"), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		t.Fatalf("写锁 pid 失败: %v", err)
	}

	orig := buildLockTimeout
	buildLockTimeout = 300 * time.Millisecond
	t.Cleanup(func() { buildLockTimeout = orig })

	degraded := BuildServer(t)
	stableDir := filepath.Dir(stable)
	if degraded == stable || filepath.Dir(degraded) == stableDir {
		t.Fatalf("降级返回路径不应落在稳定目录 %s: %s", stableDir, degraded)
	}
	if out, err := exec.Command(degraded, "-version").CombinedOutput(); err != nil {
		t.Fatalf("降级产物应可执行（-version 退出码非零）: %v\n%s", err, out)
	}
}

// TestBuildServerParallel 两个并行子测试同时 BuildServer：锁互斥与进程内
// 串行化之下都成功，副本都存在且可执行。
func TestBuildServerParallel(t *testing.T) {
	if testing.Short() {
		t.Skip("全量档专用（真实 go build 链接）")
	}
	// t.Parallel 子测试在父测试函数体结束后才恢复执行——父层循环处两个子
	// 测试尚处暂停态，对子测试产物的检查必须放进子测试体内
	t.Run("并行A", func(t *testing.T) {
		t.Parallel()
		path := BuildServer(t)
		if st, err := os.Stat(path); err != nil || st.Mode()&0o111 == 0 {
			t.Fatalf("并行子测试 A 的用例副本应存在且可执行 %s: %v", path, err)
		}
	})
	t.Run("并行B", func(t *testing.T) {
		t.Parallel()
		path := BuildServer(t)
		if st, err := os.Stat(path); err != nil || st.Mode()&0o111 == 0 {
			t.Fatalf("并行子测试 B 的用例副本应存在且可执行 %s: %v", path, err)
		}
	})
}

// lockSpan 记录一次持锁的时间区间，供并发持锁重叠断言。
type lockSpan struct {
	acquired time.Time
	released time.Time
}

// TestBuildServerConcurrentSelfHeal 死 pid 残留锁的并发自愈：两个 goroutine
// 同抢同一残留锁，目录 rename 原子认领保证只有一个自愈者成功——持锁区间
// 不得重叠（重叠即残留被互拆、双方同时持锁的形态），败者等待或降级；连续
// 多轮之后锁区无残留、稳定产物内容完好。竞态窗口 µs 级，单轮不保证红，
// 以多轮连跑的稳定性验证为主。
func TestBuildServerConcurrentSelfHeal(t *testing.T) {
	if testing.Short() {
		t.Skip("全量档专用（真实 go build 链接）")
	}
	root, err := FindProjectRoot()
	if err != nil {
		t.Fatalf("定位项目根失败: %v", err)
	}
	stable := stableServerArtifactPath(root)
	lockDir := stable + ".lock"

	// 稳定产物先就位并记内容哈希：并发自愈只应动锁目录，全部轮次结束后
	// 产物内容须原样（正常重建内容哈希不变，变化即并发污染）
	BuildServer(t)
	wantHash := fileHash(t, stable)

	orig := buildLockTimeout
	buildLockTimeout = 400 * time.Millisecond
	t.Cleanup(func() { buildLockTimeout = orig })

	const rounds = 5
	for round := 1; round <= rounds; round++ {
		seedStaleLock(t, lockDir, reapedChildPID(t))

		// 起跑线：两 goroutine 同帧进入抢锁，缩小调度错峰
		start := make(chan struct{})
		var (
			mu    sync.Mutex
			spans []lockSpan
		)
		var wg sync.WaitGroup
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if !acquireBuildLock(lockDir) {
					return // 等待超时降级：一方让位同样合法
				}
				acquired := time.Now()
				time.Sleep(20 * time.Millisecond) // 持锁片刻，放大互拆观察窗
				released := time.Now()            // RemoveAll 前：仍确定持锁的最后时刻
				_ = os.RemoveAll(lockDir)
				mu.Lock()
				spans = append(spans, lockSpan{acquired: acquired, released: released})
				mu.Unlock()
			}()
		}
		close(start)
		wg.Wait()

		if len(spans) == 0 {
			t.Fatalf("第 %d 轮双方都未取到锁：死 pid 残留自愈应有一方成功", round)
		}
		sort.Slice(spans, func(i, j int) bool { return spans[i].acquired.Before(spans[j].acquired) })
		for i := 1; i < len(spans); i++ {
			if spans[i].acquired.Before(spans[i-1].released) {
				t.Fatalf("第 %d 轮持锁区间重叠（残留被互拆、双方同时持锁）: %+v", round, spans)
			}
		}
		if _, err := os.Stat(lockDir); !os.IsNotExist(err) {
			t.Fatalf("第 %d 轮结束后锁应已释放: %s", round, lockDir)
		}
		if matches, _ := filepath.Glob(lockDir + ".stale.*"); len(matches) > 0 {
			t.Fatalf("第 %d 轮结束后不应残留自愈认领目录: %v", round, matches)
		}
	}

	if got := fileHash(t, stable); got != wantHash {
		t.Fatalf("并发自愈轮次结束后稳定产物内容变化（被并发重建污染？）: %s", stable)
	}
	if out, err := exec.Command(stable, "-version").CombinedOutput(); err != nil {
		t.Fatalf("稳定产物应仍可执行: %v\n%s", err, out)
	}
}

// seedStaleLock 建死 pid 残留锁；他进程恰在此刻持真锁则避让重试，持续被占
// 跳过用例（跨进程竞争下以稳定性优先）。
func seedStaleLock(t *testing.T, lockDir string, deadPID int) {
	t.Helper()
	for attempt := 0; attempt < 20; attempt++ {
		if err := os.Mkdir(lockDir, 0o755); err == nil {
			if err := os.WriteFile(filepath.Join(lockDir, "pid"), []byte(strconv.Itoa(deadPID)), 0o644); err != nil {
				t.Fatalf("写残留锁 pid 失败 %s: %v", lockDir, err)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Skipf("锁持续被占（并发测试进程），跳过并发自愈用例: %s", lockDir)
}

// reapedChildPID 起一个立即退出的子进程并收尸，返回其 pid——Wait 收尸后
// 该 pid 必然已死（探活信号返回 ESRCH）。
func reapedChildPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("go", "version")
	if err := cmd.Start(); err != nil {
		t.Fatalf("起探活子进程失败: %v", err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Fatalf("探活子进程退出异常: %v", err)
	}
	return pid
}
