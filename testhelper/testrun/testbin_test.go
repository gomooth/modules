package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFindProjectRoot(t *testing.T) {
	// go test 的用例进程 cwd 是包目录自身，"." 即从包目录逐级向上找
	root, ok := findProjectRoot(".")
	require.True(t, ok, "本仓根有 go.mod，应能找到项目根")
	assert.FileExists(t, filepath.Join(root, "go.mod"))
}

func TestFindProjectRootMissing(t *testing.T) {
	_, ok := findProjectRoot(t.TempDir())
	assert.False(t, ok, "临时目录逐级向上找不到 go.mod")
}

func TestModuleLastName(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"),
		[]byte("module github.com/gomooth/quick-server-template\n\ngo 1.27\n"), 0o600))
	assert.Equal(t, "quick-server-template", moduleLastName(root))
	assert.Equal(t, "mod", moduleLastName(t.TempDir()), "无 go.mod 或解析失败回 mod")
}

func TestModuleKey(t *testing.T) {
	gitOK := func(string) (string, error) { return "/repo/.git", nil }
	a, b := "/repo", "/repo/.worktrees/feat"
	assert.Equal(t, moduleKey(a, gitOK), moduleKey(b, gitOK), "同一 git 仓的两棵 worktree 同键")
	assert.Equal(t, "mod-"+hash8("/repo/.git"), moduleKey(a, gitOK), "末段（无 go.mod 取 mod）+ git 公共目录哈希前 8 位")

	gitOther := func(string) (string, error) { return "/other/.git", nil }
	assert.NotEqual(t, moduleKey(a, gitOK), moduleKey(a, gitOther), "不同 git 仓不同键")
}

func TestModuleKeyFallsBackWithoutGit(t *testing.T) {
	gitErr := func(string) (string, error) { return "", errors.New("not a git repository") }
	gitRel := func(string) (string, error) { return ".git", nil } // 旧版 git 不识 --path-format，输出相对路径
	a, b := "/repo", "/repo/.worktrees/feat"
	assert.Equal(t, "mod-"+hash8(a), moduleKey(a, gitErr), "git 失败按仓根路径哈希（无 go.mod 末段取 mod）")
	assert.NotEqual(t, moduleKey(a, gitErr), moduleKey(b, gitErr), "回退后两棵树不同键（无法共享，但不会撞车）")
	assert.Equal(t, moduleKey(a, gitErr), moduleKey(a, gitRel), "非绝对路径输出同样回退")
}

func TestGitCommonDirRealRepo(t *testing.T) {
	root, ok := findProjectRoot(".")
	require.True(t, ok)
	dir, err := gitCommonDir(root)
	require.NoError(t, err, "本仓是 git 仓")
	assert.True(t, filepath.IsAbs(dir), "输出应为绝对路径: %s", dir)
	_, err = gitCommonDir(t.TempDir())
	assert.Error(t, err, "非 git 目录应报错")
}

func TestWorktreeKey(t *testing.T) {
	assert.Len(t, worktreeKey("/repo"), 8)
	assert.Equal(t, worktreeKey("/repo"), worktreeKey("/repo"))
	assert.NotEqual(t, worktreeKey("/repo"), worktreeKey("/repo/wt"))
}

func TestTestbinBase(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"),
		[]byte("module example.com/app\n\ngo 1.27\n"), 0o600))
	cache := func() (string, error) { return "/Users/u/Library/Caches", nil }
	git := func(string) (string, error) { return "/repo/.git", nil }

	// 显式目录：信任，base 即该目录
	base, explicit, ok := testbinBase(envOf(map[string]string{"TESTRUN_TESTBIN_DIR": "/x/y"}), cache, root, git)
	require.True(t, ok)
	assert.True(t, explicit)
	assert.Equal(t, "/x/y", base)

	// 缺省：用户缓存目录 / go-testbin / <模块键>
	base, explicit, ok = testbinBase(envOf(nil), cache, root, git)
	require.True(t, ok)
	assert.False(t, explicit)
	assert.Equal(t, filepath.Join("/Users/u/Library/Caches", "go-testbin", "app-"+hash8("/repo/.git")), base)

	// UserCacheDir 不可用：回退 .dist/testbin（gitignore 守卫、单目录旧语义）；守卫要 git 仓
	require.NoError(t, exec.Command("git", "init", root).Run(), "夹具仓 git init 失败")
	cacheErr := func() (string, error) { return "", errors.New("neither $XDG_CACHE_HOME nor $HOME are defined") }
	_, _, ok = testbinBase(envOf(nil), cacheErr, root, git)
	assert.False(t, ok, "仓根无 .gitignore 时回退位置不被忽略，不缓存")
	require.NoError(t, os.WriteFile(filepath.Join(root, ".gitignore"), []byte(".dist\n"), 0o600))
	base, explicit, ok = testbinBase(envOf(nil), cacheErr, root, git)
	require.True(t, ok)
	assert.True(t, explicit, "回退位置按单目录旧语义处理")
	assert.Equal(t, filepath.Join(root, ".dist", "testbin"), base)
}

func TestDistTestbinDirGuard(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"),
		[]byte("module example.com/fixture\n\ngo 1.24\n"), 0o600))
	require.NoError(t, exec.Command("git", "init", root).Run(), "夹具仓 git init 失败")
	_, ok := distTestbinDir(root)
	assert.False(t, ok, ".dist 未被 git 忽略则不缓存")
	require.NoError(t, os.WriteFile(filepath.Join(root, ".gitignore"), []byte(".dist\n"), 0o600))
	dir, ok := distTestbinDir(root)
	require.True(t, ok)
	assert.Equal(t, filepath.Join(root, ".dist", "testbin"), dir)
}

func TestAcquireTestbin(t *testing.T) {
	dir := t.TempDir()
	release, ok := acquireTestbin(dir, time.Now())
	require.True(t, ok)
	raw, err := os.ReadFile(filepath.Join(dir, ".lock"))
	require.NoError(t, err)
	assert.Equal(t, strconv.Itoa(os.Getpid()), strings.TrimSpace(string(raw)), "锁文件应写入本进程 pid")

	// 未释放再取：持有者 pid 活且未超龄，判忙
	_, ok = acquireTestbin(dir, time.Now())
	assert.False(t, ok, "锁被活进程持有应判忙")

	release()
	_, err = os.Stat(filepath.Join(dir, ".lock"))
	require.True(t, os.IsNotExist(err), "释放应删除锁文件")

	release2, ok := acquireTestbin(dir, time.Now())
	require.True(t, ok, "释放后应可重新取得")
	release2()
}

func TestAcquireTestbinStale(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, ".lock")

	// 死 pid：pid 0 是进程组哨兵值，所有平台的 pidAlive 都判死（高位假 pid 在不探测进程的
	// 平台会被判活）；遗留锁自愈
	require.NoError(t, os.WriteFile(lock, []byte("0\n"), 0o600))
	release, ok := acquireTestbin(dir, time.Now())
	require.True(t, ok, "死 pid 的遗留锁应自愈")
	raw, err := os.ReadFile(lock)
	require.NoError(t, err)
	assert.Equal(t, strconv.Itoa(os.Getpid()), strings.TrimSpace(string(raw)), "自愈后锁应换写本进程 pid")
	release()

	// 锁内容不是合法 pid 且已超龄：同样自愈（未超龄按持有计，见 TestAcquireTestbinHalfWrittenLockHeld）
	require.NoError(t, os.WriteFile(lock, []byte("not-a-pid\n"), 0o600))
	old := time.Now().Add(-(slotStaleAge + time.Minute))
	require.NoError(t, os.Chtimes(lock, old, old))
	release, ok = acquireTestbin(dir, time.Now())
	require.True(t, ok, "非法 pid 内容的超龄遗留锁应自愈")
	release()

	// pid 活（本进程）但锁超龄：防遗留悬挂，按超龄自愈
	require.NoError(t, os.WriteFile(lock, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600))
	old = time.Now().Add(-(slotStaleAge + time.Minute))
	require.NoError(t, os.Chtimes(lock, old, old))
	release, ok = acquireTestbin(dir, time.Now())
	require.True(t, ok, "超龄锁即使 pid 活也应自愈")
	release()
}

func TestAcquireTestbinHalfWrittenLockHeld(t *testing.T) {
	// 半写锁（持有者已创建、尚未写完 pid）且 mtime 未超龄：按持有计——判忙且不拆锁，
	// 否则并发输家会把正在写入的锁当遗留拆掉、双方各自拿锁，单路锁失效。
	// 空内容与非法 pid 两种半写形态都封住。
	for _, content := range []string{"", "not-a-pid\n"} {
		dir := t.TempDir()
		lock := filepath.Join(dir, ".lock")
		require.NoError(t, os.WriteFile(lock, []byte(content), 0o600))

		release, ok := acquireTestbin(dir, time.Now())
		assert.False(t, ok, "半写内容 %q 未超龄应判持有（忙）", content)
		assert.Nil(t, release)
		raw, err := os.ReadFile(lock)
		require.NoError(t, err, "判忙时不得拆锁")
		assert.Equal(t, content, string(raw), "锁内容应原样保留")

		// 同内容超龄后仍走原自愈
		old := time.Now().Add(-(slotStaleAge + time.Minute))
		require.NoError(t, os.Chtimes(lock, old, old))
		release, ok = acquireTestbin(dir, time.Now())
		require.True(t, ok, "半写内容 %q 超龄应自愈", content)
		release()
	}
}

func TestPruneTestbin(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	mk := func(name string, mod time.Time) {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))
		require.NoError(t, os.Chtimes(path, mod, mod))
	}
	old := now.Add(-time.Hour)
	fresh := now.Add(-time.Minute)
	mk("a.test", old)
	mk("b.test.exe", old)
	mk("c.test", fresh)
	mk(".lock", old)
	mk("keep.txt", old)
	// 各路子目录（r<N>）里的产物同样纳入；目录不看 mtime、不删，哪怕名字像产物
	mk("r0/svc.test", old)
	mk("r1/svc.test", fresh)
	mk("r1/deep/dao.test.exe", old)
	mk("r0/.lock", old)
	mk("r0/keep.txt", old)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "r2", "dir.test"), 0o700))
	require.NoError(t, os.Chtimes(filepath.Join(dir, "r2", "dir.test"), old, old))
	require.NoError(t, os.Chtimes(filepath.Join(dir, "r0"), old, old))

	assert.Equal(t, 4, pruneTestbin(dir, 30*time.Minute, now), "递归只清超龄的 *.test 与 *.test.exe 文件")
	assert.NoFileExists(t, filepath.Join(dir, "a.test"))
	assert.NoFileExists(t, filepath.Join(dir, "b.test.exe"))
	assert.FileExists(t, filepath.Join(dir, "c.test"), "未超龄产物保留")
	assert.FileExists(t, filepath.Join(dir, ".lock"), "锁文件不清理")
	assert.FileExists(t, filepath.Join(dir, "keep.txt"), "非产物文件不清理")
	assert.NoFileExists(t, filepath.Join(dir, "r0", "svc.test"), "路子目录里的超龄产物一并清")
	assert.FileExists(t, filepath.Join(dir, "r1", "svc.test"), "路子目录里的未超龄产物保留")
	assert.NoFileExists(t, filepath.Join(dir, "r1", "deep", "dao.test.exe"), "更深层子目录同样递归")
	assert.FileExists(t, filepath.Join(dir, "r0", ".lock"), "子目录内非产物文件不清理")
	assert.FileExists(t, filepath.Join(dir, "r0", "keep.txt"))
	assert.DirExists(t, filepath.Join(dir, "r0"), "子目录本身不删（哪怕 mtime 超龄）")
	assert.DirExists(t, filepath.Join(dir, "r2", "dir.test"), "名字像产物的目录不删")

	// maxAge<=0 关闭清理
	mk("d.test", old)
	mk("r0/e.test", old)
	assert.Equal(t, 0, pruneTestbin(dir, 0, now), "maxAge=0 关闭清理")
	assert.FileExists(t, filepath.Join(dir, "d.test"))
	assert.FileExists(t, filepath.Join(dir, "r0", "e.test"))
	assert.Equal(t, 0, pruneTestbin(dir, -time.Minute, now), "负 maxAge 同样关闭")
	assert.FileExists(t, filepath.Join(dir, "d.test"))
}

func TestTestbinMaxAge(t *testing.T) {
	assert.Equal(t, 5*24*time.Hour, testbinMaxAge(envOf(nil)), "缺省 5 天")
	assert.Equal(t, 7*24*time.Hour,
		testbinMaxAge(envOf(map[string]string{"TESTRUN_TESTBIN_DAYS": "7"})))
	assert.Equal(t, time.Duration(0),
		testbinMaxAge(envOf(map[string]string{"TESTRUN_TESTBIN_DAYS": "0"})), "0 关闭清理")
	assert.Equal(t, 5*24*time.Hour,
		testbinMaxAge(envOf(map[string]string{"TESTRUN_TESTBIN_DAYS": "abc"})), "非法值回缺省")
	assert.Equal(t, 5*24*time.Hour,
		testbinMaxAge(envOf(map[string]string{"TESTRUN_TESTBIN_DAYS": "-1"})), "负值回缺省")
}

func TestPruneTestbinModule(t *testing.T) {
	base := t.TempDir()
	now := time.Now()
	old := now.Add(-6 * 24 * time.Hour)
	mk := func(rel, content string, mod time.Time) string {
		p := filepath.Join(base, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
		require.NoError(t, os.Chtimes(p, mod, mod))
		return p
	}
	// 共享目录：一个超龄、一个新鲜；r1 清空后目录应删
	mk("r0/old.test", "x", old)
	mk("r0/new.test", "x", now)
	mk("r1/only.test", "x", old)
	// 兄弟 worktree ab12cd34：.worktree 指向已不存在的路径 → 孤儿，即使产物全新也整目录回收
	// （目录本身已旧——刚创建的目录有 1 分钟取锁窗口不回收）
	mk("ab12cd34/.worktree", "/gone/ab12cd34\n", old)
	mk("ab12cd34/r0/svc.test", "x", now)
	require.NoError(t, os.Chtimes(filepath.Join(base, "ab12cd34"), old, old))
	// 兄弟 worktree ef567890：被本进程活锁持有 → 整个跳过
	mk("ef567890/r0/svc.test", "x", old)
	mk("ef567890/r0/old2.test", "x", old)
	require.NoError(t, os.WriteFile(filepath.Join(base, "ef567890", ".lock"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600))
	// 自己 cd00ef12：持锁（本进程）照清；有新产物，目录保留
	self := "cd00ef12"
	mk(self+"/.worktree", base+"\n", old)
	mk(self+"/r0/mine.test", "x", old)
	mk(self+"/r2/keep.test", "x", now)
	require.NoError(t, os.WriteFile(filepath.Join(base, self, ".lock"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600))

	removed := pruneTestbinModule(base, filepath.Join(base, self), 5*24*time.Hour, now)
	assert.Equal(t, 4, removed, "共享 2（r0/old、r1/only）+ 孤儿 1（ab12cd34）+ 自己 1（mine）")

	assert.NoFileExists(t, filepath.Join(base, "r0", "old.test"))
	assert.FileExists(t, filepath.Join(base, "r0", "new.test"), "未超龄保留")
	assert.NoDirExists(t, filepath.Join(base, "r1"), "清空的路目录删除")
	assert.NoDirExists(t, filepath.Join(base, "ab12cd34"), "孤儿 worktree 整目录回收")
	assert.FileExists(t, filepath.Join(base, "ef567890", "r0", "svc.test"), "存活锁的兄弟目录不碰")
	assert.NoFileExists(t, filepath.Join(base, self, "r0", "mine.test"), "自己持锁的目录照清")
	assert.FileExists(t, filepath.Join(base, self, "r2", "keep.test"))
	assert.DirExists(t, filepath.Join(base, self), "仍有产物的 worktree 目录保留")

	// maxAge<=0 关闭
	assert.Equal(t, 0, pruneTestbinModule(base, "", 0, now))
}

func TestPruneTestbinModuleEmptyWorktreeDir(t *testing.T) {
	base := t.TempDir()
	now := time.Now()
	old := now.Add(-3 * time.Hour)
	mk := func(rel, content string) string {
		p := filepath.Join(base, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
		return p
	}
	// 非孤儿、无产物、目录本身已旧：回收（下次用时重建）
	mk("live0001/.worktree", base+"\n")
	require.NoError(t, os.Chtimes(filepath.Join(base, "live0001"), old, old))
	// 非孤儿、有产物：保留
	mk("live0002/.worktree", base+"\n")
	mk("live0002/r0/a.test", "x")
	// 刚创建（1 分钟内）、尚无产物：可能是另一路 acquireTestbin 刚 MkdirAll、还没写完锁——不回收
	mk("live0003/.worktree", base+"\n")

	pruneTestbinModule(base, "", 5*24*time.Hour, now)
	assert.NoDirExists(t, filepath.Join(base, "live0001"))
	assert.DirExists(t, filepath.Join(base, "live0002"))
	assert.FileExists(t, filepath.Join(base, "live0002", "r0", "a.test"))
	assert.DirExists(t, filepath.Join(base, "live0003"), "近 1 分钟内创建的目录不回收（取锁窗口）")
}

func TestModuleMarker(t *testing.T) {
	dir := t.TempDir()
	_, ok := readModuleMarker(dir)
	assert.False(t, ok, "未写标记读不到")
	require.NoError(t, writeModuleMarker(dir, "/repo/.git"))
	id, ok := readModuleMarker(dir)
	require.True(t, ok)
	assert.Equal(t, "/repo/.git", id)
	// 空内容视为无标记
	require.NoError(t, os.WriteFile(filepath.Join(dir, moduleMarkerName), []byte("\n"), 0o600))
	_, ok = readModuleMarker(dir)
	assert.False(t, ok)
}

func TestModuleID(t *testing.T) {
	gitOK := func(string) (string, error) { return "/repo/.git", nil }
	gitErr := func(string) (string, error) { return "", errors.New("not a git repository") }
	assert.Equal(t, "/repo/.git", moduleID("/repo", gitOK), "git 公共目录即身份")
	assert.Equal(t, "/repo", moduleID("/repo", gitErr), "非 git 回退仓根")
}

func TestDiscardOwnPrivateDir(t *testing.T) {
	// 某树先落私有（当时共享锁忙）、后拿到共享锁：私有副本已冗余，立即回收，不等 5 天；
	// 同树并发第二路可能正持有私有锁 → 不动；刚创建（1 分钟内）的目录也可能在取锁窗口 → 不动
	base := t.TempDir()
	now := time.Now()
	old := now.Add(-3 * time.Hour)
	priv := filepath.Join(base, "ab12cd34")
	require.NoError(t, os.MkdirAll(filepath.Join(priv, "r0"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(priv, "r0", "a.test"), []byte("x"), 0o600))
	require.NoError(t, os.Chtimes(priv, old, old))

	// 被存活进程持锁：不回收
	require.NoError(t, os.WriteFile(filepath.Join(priv, ".lock"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600))
	assert.False(t, discardOwnPrivateDir(priv, now))
	assert.DirExists(t, priv)

	// 无锁且已旧（上一轮释放锁会刷新目录 mtime，1 分钟后才算旧）：回收
	require.NoError(t, os.Remove(filepath.Join(priv, ".lock")))
	require.NoError(t, os.Chtimes(priv, old, old))
	assert.True(t, discardOwnPrivateDir(priv, now))
	assert.NoDirExists(t, priv)

	// 刚创建：取锁窗口内不动
	require.NoError(t, os.MkdirAll(priv, 0o700))
	assert.False(t, discardOwnPrivateDir(priv, now), "近 1 分钟内创建的目录不回收")
	assert.DirExists(t, priv)

	// 不存在 / 空路径：无事
	assert.False(t, discardOwnPrivateDir(filepath.Join(base, "no-such"), now))
	assert.False(t, discardOwnPrivateDir("", now))
}

func TestPruneSiblingModules(t *testing.T) {
	// go-testbin 父目录下的兄弟模块：仓库搬家 / 重新 clone / 项目删除后，旧模块键目录成孤儿，
	// 由任何持有共享锁的协调器顺手回收；非孤儿按同一超龄线清；持锁的跳过
	root := t.TempDir()
	now := time.Now()
	old := now.Add(-6 * 24 * time.Hour)
	mk := func(rel, content string, mod time.Time) string {
		p := filepath.Join(root, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
		if !mod.IsZero() {
			require.NoError(t, os.Chtimes(p, mod, mod))
		}
		return p
	}
	self := filepath.Join(root, "app-11111111")
	mk("app-11111111/.module", root+"\n", time.Time{}) // 身份路径须真实存在：用夹具根目录
	mk("app-11111111/.lock", strconv.Itoa(os.Getpid())+"\n", time.Time{})
	mk("app-11111111/r0/keep.test", "x", now)
	// 孤儿模块：.module 所指 git 公共目录已不存在 → 整目录回收（产物全新也回收）
	mk("app-22222222/.module", "/gone/.git\n", old)
	mk("app-22222222/r0/fresh.test", "x", now)
	require.NoError(t, os.Chtimes(filepath.Join(root, "app-22222222"), old, old))
	// 非孤儿模块：只清超龄
	mk("app-33333333/.module", root+"\n", time.Time{})
	mk("app-33333333/r0/old.test", "x", old)
	mk("app-33333333/r0/keep.test", "x", now)
	// 孤儿但被存活进程持锁：跳过
	mk("app-44444444/.module", "/gone/.git\n", old)
	require.NoError(t, os.Chtimes(filepath.Join(root, "app-44444444"), old, old))
	mk("app-44444444/r0/held.test", "x", now)
	mk("app-44444444/.lock", strconv.Itoa(os.Getpid())+"\n", time.Time{})

	removed := pruneSiblingModules(root, self, 5*24*time.Hour, now)
	assert.Equal(t, 2, removed, "孤儿模块 1 + 非孤儿模块超龄 1")
	assert.DirExists(t, self, "自己不碰")
	assert.NoDirExists(t, filepath.Join(root, "app-22222222"), "孤儿模块整目录回收")
	assert.NoFileExists(t, filepath.Join(root, "app-33333333", "r0", "old.test"))
	assert.FileExists(t, filepath.Join(root, "app-33333333", "r0", "keep.test"))
	assert.DirExists(t, filepath.Join(root, "app-44444444"), "持锁的兄弟模块不碰")
}

func TestCleanTestbinAll(t *testing.T) {
	base := t.TempDir()
	now := time.Now()
	mk := func(rel string) string {
		p := filepath.Join(base, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
		return p
	}
	mk("r0/a.test")
	mk("r1/b.test.exe")
	mk("keep.txt")
	mk("wt000001/.worktree") // 标记所指路径不存在 → 孤儿；无产物即回收
	mk("wt000002/r0/c.test")
	// 目录本身已旧（刚创建的目录有 1 分钟取锁窗口不回收）
	old := now.Add(-3 * time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(base, "wt000001"), old, old))
	require.NoError(t, os.Chtimes(filepath.Join(base, "wt000002"), old, old))

	assert.Equal(t, 3, cleanTestbinAll(base, false, now))
	assert.NoFileExists(t, filepath.Join(base, "r0", "a.test"))
	assert.NoDirExists(t, filepath.Join(base, "r0"), "清空的路目录回收")
	assert.NoDirExists(t, filepath.Join(base, "r1"))
	assert.FileExists(t, filepath.Join(base, "keep.txt"), "非产物文件不碰")
	assert.NoDirExists(t, filepath.Join(base, "wt000001"), "无产物的 worktree 目录回收")
	assert.NoDirExists(t, filepath.Join(base, "wt000002"))
	assert.Equal(t, 0, cleanTestbinAll(base, false, now), "再清为 0")
}

func TestCleanTestbinAllSkipsLiveLock(t *testing.T) {
	base := t.TempDir()
	now := time.Now()
	mk := func(rel string) string {
		p := filepath.Join(base, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
		return p
	}
	mk("r0/shared.test")
	mk("busy0001/r0/held.test")
	mk("busy0001/.worktree")
	require.NoError(t, os.WriteFile(filepath.Join(base, "busy0001", ".lock"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600))
	mk("idle0002/r0/free.test")
	require.NoError(t, os.Chtimes(filepath.Join(base, "idle0002"), now.Add(-3*time.Hour), now.Add(-3*time.Hour)))

	removed := cleanTestbinAll(base, false, now)
	assert.Equal(t, 2, removed, "共享 1 + 无锁 worktree 1；持锁目录跳过")
	assert.NoFileExists(t, filepath.Join(base, "r0", "shared.test"))
	assert.FileExists(t, filepath.Join(base, "busy0001", "r0", "held.test"), "存活锁的目录不碰")
	assert.NoDirExists(t, filepath.Join(base, "idle0002"))
}

func TestCleanTestbinAllExplicitKeepsUnrelatedDirs(t *testing.T) {
	// 显式目录是用户指定位置：只清产物与空的路目录，不把无关子目录当 worktree 目录回收
	base := t.TempDir()
	now := time.Now()
	mk := func(rel string) string {
		p := filepath.Join(base, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
		return p
	}
	mk("r0/a.test")
	require.NoError(t, os.MkdirAll(filepath.Join(base, "foo"), 0o700)) // 无关空目录
	mk("bar/.worktree")                                                // 无关目录恰有同名标记

	assert.Equal(t, 1, cleanTestbinAll(base, true, now))
	assert.NoDirExists(t, filepath.Join(base, "r0"), "清空的路目录回收")
	assert.DirExists(t, filepath.Join(base, "foo"), "无关空目录不碰")
	assert.DirExists(t, filepath.Join(base, "bar"), "无关目录不碰")
}

func TestStripLdflags(t *testing.T) {
	args, ok := splitTestArgs([]string{"-short", "./..."})
	require.True(t, ok)

	v, ok := stripLdflags(envOf(nil), true, args)
	assert.True(t, ok)
	assert.Equal(t, "-s -w", v, "缺省注入 -s -w")

	// TESTRUN_STRIP=0 关闭 strip：注入了 -o（产物落缓存目录）就至少保住 -w
	v, ok = stripLdflags(envOf(map[string]string{"TESTRUN_STRIP": "0"}), true, args)
	assert.True(t, ok)
	assert.Equal(t, "-w", v, "注入了 -o 就至少保住 -w")

	// 未注入 -o 时 STRIP=0 全关
	_, ok = stripLdflags(envOf(map[string]string{"TESTRUN_STRIP": "0"}), false, args)
	assert.False(t, ok)

	// 命令行已有 -ldflags（分离形式）不改
	withLd, ok := splitTestArgs([]string{"-ldflags", "-s", "./..."})
	require.True(t, ok)
	_, ok = stripLdflags(envOf(nil), true, withLd)
	assert.False(t, ok, "显式给了 -ldflags 不改")

	// 命令行已有 -ldflags（等号形式）同样不改
	withLdEq, ok := splitTestArgs([]string{"-ldflags=-s", "./..."})
	require.True(t, ok)
	_, ok = stripLdflags(envOf(nil), true, withLdEq)
	assert.False(t, ok, "等号形式的 -ldflags 同样不改")
}

func TestPlanTestbin(t *testing.T) {
	cases := []struct {
		name string
		p    testbinParams
		want []testbinCandidate
	}{
		{"显式目录 + trim 缺省（注入）→ 单目录计 shared",
			testbinParams{explicit: "/x/y", trim: trimAbsent},
			[]testbinCandidate{{"shared", "/x/y"}}},
		{"显式目录 + trim 显式关闭 → private",
			testbinParams{explicit: "/x/y", trim: trimOff},
			[]testbinCandidate{{"private", "/x/y"}}},
		{"trim 生效 → 先共享、忙则私有",
			testbinParams{base: "/c/m", worktreeDir: "/c/m/ab12cd34", trim: trimOn},
			[]testbinCandidate{{"shared", "/c/m"}, {"private", "/c/m/ab12cd34"}}},
		{"trim 缺省（注入）同样可共享",
			testbinParams{base: "/c/m", worktreeDir: "/c/m/ab12cd34", trim: trimAbsent},
			[]testbinCandidate{{"shared", "/c/m"}, {"private", "/c/m/ab12cd34"}}},
		{"trim 显式关闭 → 恒私有",
			testbinParams{base: "/c/m", worktreeDir: "/c/m/ab12cd34", trim: trimOff},
			[]testbinCandidate{{"private", "/c/m/ab12cd34"}}},
		{"既无显式目录也无 base → 无候选",
			testbinParams{trim: trimOn}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, planTestbin(c.p))
		})
	}
}

func TestWorktreeMarker(t *testing.T) {
	dir := t.TempDir()
	_, ok := readWorktreeMarker(dir)
	assert.False(t, ok, "未写标记读不到")
	require.NoError(t, writeWorktreeMarker(dir, "/repo/wt"))
	got, ok := readWorktreeMarker(dir)
	require.True(t, ok)
	assert.Equal(t, "/repo/wt", got)
}

func TestCleanLegacyTestbin(t *testing.T) {
	root := t.TempDir()
	assert.False(t, cleanLegacyTestbin(root), "旧位置不存在返回 false")
	legacy := filepath.Join(root, ".dist", "testbin", "r0")
	require.NoError(t, os.MkdirAll(legacy, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(legacy, "a.test"), []byte("x"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".dist", "keep"), []byte("x"), 0o600))
	assert.True(t, cleanLegacyTestbin(root))
	assert.NoDirExists(t, filepath.Join(root, ".dist", "testbin"))
	assert.FileExists(t, filepath.Join(root, ".dist", "keep"), "只清 testbin，.dist 其他内容不碰")
}
