package main

import (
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

func TestResolveTestbinDir(t *testing.T) {
	root, ok := findProjectRoot(".")
	require.True(t, ok)

	dir, ok := resolveTestbinDir(envOf(nil), root)
	require.True(t, ok, ".dist 在本仓已被 git 忽略")
	assert.Equal(t, filepath.Join(root, ".dist", "testbin"), dir)

	dir, ok = resolveTestbinDir(envOf(map[string]string{"TESTRUN_TESTBIN_DIR": "/x/y"}), root)
	assert.True(t, ok, "显式给出缓存目录即信任，不做忽略守卫")
	assert.Equal(t, "/x/y", dir)
}

func TestResolveTestbinDirUnignoredDist(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"),
		[]byte("module example.com/fixture\n\ngo 1.24\n"), 0o600))
	require.NoError(t, exec.Command("git", "init", root).Run(), "夹具仓 git init 失败")

	// 未写 .gitignore：.dist 未被忽略，不启用缓存
	_, ok := resolveTestbinDir(envOf(nil), root)
	assert.False(t, ok, ".dist 未被 git 忽略则不缓存")

	// 写入含 .dist 的 .gitignore：守卫放行
	require.NoError(t, os.WriteFile(filepath.Join(root, ".gitignore"), []byte(".dist\n"), 0o600))
	dir, ok := resolveTestbinDir(envOf(nil), root)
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
	assert.Equal(t, 30*24*time.Hour, testbinMaxAge(envOf(nil)), "缺省 30 天")
	assert.Equal(t, 7*24*time.Hour,
		testbinMaxAge(envOf(map[string]string{"TESTRUN_TESTBIN_DAYS": "7"})))
	assert.Equal(t, time.Duration(0),
		testbinMaxAge(envOf(map[string]string{"TESTRUN_TESTBIN_DAYS": "0"})), "0 关闭清理")
	assert.Equal(t, 30*24*time.Hour,
		testbinMaxAge(envOf(map[string]string{"TESTRUN_TESTBIN_DAYS": "abc"})), "非法值回缺省")
	assert.Equal(t, 30*24*time.Hour,
		testbinMaxAge(envOf(map[string]string{"TESTRUN_TESTBIN_DAYS": "-1"})), "负值回缺省")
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

func TestTestbinPlanStates(t *testing.T) {
	// state 三态即摘要 testbin= 字段的全部词汇：on（缓存启用并已注入）/
	// off（未走缓存）/ busy（缓存锁被其他进程持有）；多路执行装配时消费
	assert.Equal(t, "on", testbinPlan{state: "on", dir: "/d"}.state)
	assert.Equal(t, "off", testbinPlan{state: "off"}.state)
	assert.Equal(t, "busy", testbinPlan{state: "busy"}.state)
}
