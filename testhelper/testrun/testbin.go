package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// defaultTestbinDays 缓存产物清理的超龄缺省天数（对齐 GOCACHE 的 5 天未用线）
const defaultTestbinDays = 5

// acquireFreshAge 目录的取锁窗口：acquireTestbin 先 MkdirAll 再写锁，其间并发整理若把空目录当
// 「只剩标记」回收，取锁方会莫名落到裸跑——目录自身 mtime 在此窗口内一律不回收（与编译残留的
// 闲时判定窗口同为 1 分钟，但各自独立）
const acquireFreshAge = time.Minute

// findProjectRoot 从 cwd 逐级向上找含 go.mod 的项目根；找不到返回 false。
// 不改变进程 cwd，返回绝对路径。
func findProjectRoot(cwd string) (string, bool) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return "", false
	}
	for {
		if _, err := os.Stat(filepath.Join(abs, "go.mod")); err == nil {
			return abs, true
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return "", false
		}
		abs = parent
	}
}

// hash8 字符串的 sha256 前 8 位 hex（目录键）
func hash8(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:8]
}

// moduleLastName 模块路径末段：读 <root>/go.mod 首个 module 行；任何失败返回 "mod"
func moduleLastName(root string) string {
	raw, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "mod"
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "module ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return "mod"
		}
		return path.Base(fields[1])
	}
	return "mod"
}

// gitCommonDir 仓的 git 公共目录绝对路径（同一仓的所有 worktree 同值）；
// 非 git 仓、git 不可用或输出非绝对路径（旧版 git 不识 --path-format）一律报错
func gitCommonDir(root string) (string, error) {
	cmd := exec.Command("git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	dir := strings.TrimSpace(string(out))
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("git 公共目录非绝对路径: %q", dir)
	}
	return dir, nil
}

// moduleID 模块身份：git 公共目录（worktree 共享同值）；取不到按仓根绝对路径——两个不同项目
// 模块末段同名（都叫 server-api）时靠身份哈希区分
func moduleID(root string, commonDir func(string) (string, error)) string {
	if dir, err := commonDir(root); err == nil && filepath.IsAbs(dir) {
		return dir
	}
	return root
}

// moduleKey 模块键：<模块路径末段>-<hash8(模块身份)>
func moduleKey(root string, commonDir func(string) (string, error)) string {
	return moduleLastName(root) + "-" + hash8(moduleID(root, commonDir))
}

// moduleMarkerName 模块目录里记录模块身份（git 公共目录路径）的标记文件名：兄弟模块目录据此
// 判孤儿——仓库搬家 / 重新 clone / 项目删除后，旧模块键目录无人再访问，由持共享锁的协调器回收
const moduleMarkerName = ".module"

// writeModuleMarker 在模块目录写 <dir>/.module，内容为模块身份
func writeModuleMarker(dir, id string) error {
	return os.WriteFile(filepath.Join(dir, moduleMarkerName), []byte(id+"\n"), 0o600)
}

// readModuleMarker 读模块身份标记；无标记或空内容返回 false
func readModuleMarker(dir string) (string, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, moduleMarkerName))
	if err != nil {
		return "", false
	}
	id := strings.TrimSpace(string(raw))
	return id, id != ""
}

func pruneSiblingModules(root, self string, maxAge time.Duration, now time.Time) int {
	if maxAge <= 0 {
		return 0
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sib := filepath.Join(root, e.Name())
		if sib == self || lockHeldByLiveProcess(filepath.Join(sib, ".lock"), now) {
			continue
		}
		if id, ok := readModuleMarker(sib); ok {
			if _, err := os.Stat(id); err != nil {
				removed += countProducts(sib)
				_ = os.RemoveAll(sib)
				continue
			}
		}
		removed += pruneTestbinModule(sib, "", maxAge, now)
	}
	return removed
}

// discardOwnPrivateDir 本树拿到共享锁后回收自己的私有副本（先落私有、后拿到共享锁时它已冗余，
// 不必等超龄）：同树并发第二路可能正持有私有锁、刚创建的目录可能在取锁窗口——两者都不动；
// 返回是否回收
func discardOwnPrivateDir(worktreeDir string, now time.Time) bool {
	if worktreeDir == "" {
		return false
	}
	info, err := os.Stat(worktreeDir)
	if err != nil || now.Sub(info.ModTime()) < acquireFreshAge {
		return false
	}
	if lockHeldByLiveProcess(filepath.Join(worktreeDir, ".lock"), now) {
		return false
	}
	return os.RemoveAll(worktreeDir) == nil
}

// worktreeKey 一棵 worktree（仓根）的私有子目录键
func worktreeKey(root string) string {
	return hash8(root)
}

// testbinBase 解析测试二进制缓存根目录：
//   - TESTRUN_TESTBIN_DIR 显式给出即信任（单目录旧语义，explicit=true）
//   - 否则 <os.UserCacheDir()>/go-testbin/<模块键>/（多 worktree 共享）
//   - UserCacheDir 不可用时回退 <仓根>/.dist/testbin（gitignore 守卫、单目录旧语义）
//
// 找不到项目根、回退位置未被忽略一律 ok=false（不缓存）
func testbinBase(getenv func(string) string, userCacheDir func() (string, error), root string, commonDir func(string) (string, error)) (base string, explicit bool, ok bool) {
	if dir := getenv("TESTRUN_TESTBIN_DIR"); dir != "" {
		return dir, true, true
	}
	if !filepath.IsAbs(root) {
		return "", false, false
	}
	cache, err := userCacheDir()
	if err != nil {
		dir, ok := distTestbinDir(root)
		return dir, true, ok
	}
	return filepath.Join(cache, "go-testbin", moduleKey(root, commonDir)), false, true
}

// distTestbinDir 回退位置 <项目根>/.dist/testbin，且仅在 .dist 已被 git 忽略时启用——
// 产物落盘不污染工作区。不在 git 仓或未忽略返回 false。
func distTestbinDir(root string) (string, bool) {
	distDir := filepath.Join(root, ".dist")
	cmd := exec.Command("git", "check-ignore", "-q", distDir)
	cmd.Dir = root
	// 退出非零：未被忽略（1）、不在 git 仓（128）、git 不可用——一律不缓存
	if err := cmd.Run(); err != nil {
		return "", false
	}
	return filepath.Join(distDir, "testbin"), true
}

// testbinParams 落位决策输入：explicit 为显式目录（非空时忽略 base / worktreeDir）；
// base 为模块根目录；worktreeDir 为本树私有子目录 <base>/<worktree 键>
type testbinParams struct {
	explicit    string
	base        string
	worktreeDir string
	trim        trimState
}

// testbinCandidate 一个可尝试的落位：state 取字面量 shared（落模块共享目录）/
// private（落本树私有子目录，或显式目录且 trimpath 关闭），与摘要 testbin= 字段一一对应
// （未注入时摘要为 off）；dir 为目录
type testbinCandidate struct {
	state string
	dir   string
}

// planTestbin 按尝试顺序给出候选目录（调用方逐个取锁，首个成功者即落位）：
// 显式目录 → 单候选，按 trim 是否关闭计 private / shared；非显式且 trimpath 关闭 →
// 只落私有（各树 build ID 不同，共享会整轮重链）；否则先共享、共享锁忙再私有。
// 既无显式目录也无 base 返回 nil。
func planTestbin(p testbinParams) []testbinCandidate {
	if p.explicit != "" {
		state := "shared"
		if p.trim == trimOff {
			state = "private"
		}
		return []testbinCandidate{{state: state, dir: p.explicit}}
	}
	if p.base == "" {
		return nil
	}
	if p.trim == trimOff {
		return []testbinCandidate{{state: "private", dir: p.worktreeDir}}
	}
	return []testbinCandidate{
		{state: "shared", dir: p.base},
		{state: "private", dir: p.worktreeDir},
	}
}

// worktreeMarkerName 私有子目录里记录所属仓根绝对路径的标记文件名（孤儿判定用）
const worktreeMarkerName = ".worktree"

// writeWorktreeMarker 在私有目录写 <dir>/.worktree，内容为仓根绝对路径
func writeWorktreeMarker(dir, root string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, worktreeMarkerName), []byte(root+"\n"), 0o600)
}

// readWorktreeMarker 读私有目录的仓根标记；无标记或读失败返回 false
func readWorktreeMarker(dir string) (string, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, worktreeMarkerName))
	if err != nil {
		return "", false
	}
	root := strings.TrimSpace(string(raw))
	return root, root != ""
}

// cleanLegacyTestbin 旧位置 <仓根>/.dist/testbin 存在即尽力删除（产物已迁到用户缓存目录）；
// 返回是否执行了删除
func cleanLegacyTestbin(root string) bool {
	legacy := filepath.Join(root, ".dist", "testbin")
	if _, err := os.Stat(legacy); err != nil {
		return false
	}
	if err := os.RemoveAll(legacy); err != nil {
		return false
	}
	fmt.Fprintf(os.Stderr, "testrun: 清理旧测试二进制缓存 %s\n", legacy)
	return true
}

// acquireTestbin 取缓存目录的单路锁：.lock 以 O_CREAT|O_EXCL 创建并写入本进程
// pid，保证同一缓存目录同一时刻只有一路启用注入。锁已存在时按持有者判定——
// pid 存活且未超 slotStaleAge（与槽位同款 2h 超龄线）视为持有中，判忙返回
// false；内容未超龄即使不是合法 pid 也按持有计（持有者可能正处在「已创建、
// 未写完」的窗口，见 lockHeldByLiveProcess）；pid 已死、或锁已超龄（含内容非法
// 的超龄锁）的遗留锁删除后重试一次（重试再撞上仍判忙）。
// release 删除锁文件，尽力而为；进程被信号杀掉时到不了这里，残留由下次
// 死 pid / 超龄判定自愈。
func acquireTestbin(dir string, now time.Time) (func(), bool) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false
	}
	lock := filepath.Join(dir, ".lock")
	create := func() bool {
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return false
		}
		defer func() { _ = f.Close() }()
		if _, err = f.WriteString(strconv.Itoa(os.Getpid()) + "\n"); err != nil {
			// 半写锁不留盘：内容是本进程 pid，留着会被自己判忙
			_ = os.Remove(lock)
			return false
		}
		return true
	}
	if !create() {
		if lockHeldByLiveProcess(lock, now) {
			return nil, false
		}
		// 死 pid / 超龄：删遗留锁后重试一次（重试再撞上仍判忙）
		_ = os.Remove(lock)
		if !create() {
			return nil, false
		}
	}
	release := func() { _ = os.Remove(lock) }
	return release, true
}

// lockHeldByLiveProcess 判定锁文件是否被存活进程持有且未超龄。锁文件刚创建、
// pid 尚未写完（空内容或非法 pid）的窗口内，并发输家读到的是半写内容——此时
// 未超龄一律按持有计，不拆不重试，否则会把正在写入的锁当遗留拆掉、双方各自
// 拿锁；超龄才按遗留锁（可自愈）处理。进程已死、锁超龄、文件消失都不算持有。
func lockHeldByLiveProcess(lock string, now time.Time) bool {
	info, err := os.Stat(lock)
	if err != nil {
		return false
	}
	fresh := now.Sub(info.ModTime()) <= slotStaleAge
	raw, err := os.ReadFile(lock)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return fresh
	}
	return pidAlive(pid) && fresh
}

// pruneTestbin 递归清理缓存目录（含各路子目录 r<N>）中超龄的测试二进制产物（*.test 与
// *.test.exe），返回删除数；只按文件自身 mtime 判定，目录不看 mtime、不删；顶层锁文件与
// 其他文件不碰。顶层的非 r<N> 子目录（模块根目录下的 worktree 私有目录）不下降——它们的
// 产物与存活锁归 pruneTestbinModule 逐目录处理。maxAge<=0 视为关闭清理。
func pruneTestbin(dir string, maxAge time.Duration, now time.Time) int {
	if maxAge <= 0 {
		return 0
	}
	removed := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != dir && filepath.Dir(path) == dir && !isRouteDirName(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".test") && !strings.HasSuffix(name, ".test.exe") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if now.Sub(info.ModTime()) > maxAge && os.Remove(path) == nil {
			removed++
		}
		return nil
	})
	return removed
}

// testbinOwners 模块根目录 base 自身（共享目录）与其一级子目录（worktree 目录，按名排序；
// r<数字> 路目录不算——它们归 base）；base 读不到时只剩自身
func testbinOwners(base string) []string {
	entries, err := os.ReadDir(base)
	if err != nil {
		return []string{base}
	}
	var wts []string
	for _, e := range entries {
		if e.IsDir() && !isRouteDirName(e.Name()) {
			wts = append(wts, filepath.Join(base, e.Name()))
		}
	}
	slices.Sort(wts)
	return append([]string{base}, wts...)
}

// pruneTestbinModule 按模块全扫：共享目录与全部 worktree 目录里的超龄产物。
// .lock 被存活进程持有的兄弟目录跳过（自己持锁的目录照清——self 即本进程持有的目录）；
// 清理后按 tidyTestbinOwner 回收目录。返回删除的产物数（孤儿整目录回收时其中产物计入）。
func pruneTestbinModule(base, self string, maxAge time.Duration, now time.Time) int {
	if maxAge <= 0 {
		return 0
	}
	removed := 0
	for _, owner := range testbinOwners(base) {
		if owner != self && lockHeldByLiveProcess(filepath.Join(owner, ".lock"), now) {
			continue
		}
		removed += pruneTestbin(owner, maxAge, now)
		removed += tidyTestbinOwner(base, owner, now)
	}
	return removed
}

// tidyTestbinOwner 目录回收：.lock 被存活进程持有的目录（含自己——产物尚未写入的私有目录
// 此刻也只剩标记与锁）一律不回收；目录自身近 acquireFreshAge 内有动静的也不回收（另一路
// acquireTestbin 刚 MkdirAll、尚未写完锁的窗口）；worktree 目录的 .worktree 所指路径已不存在 →
// 孤儿，整目录回收（返回其中产物数，下次再有人用会重建）；否则删空的 r<数字> 子目录，
// worktree 目录只剩标记/锁（或已空）也回收。共享目录（base）只删空路目录。
func tidyTestbinOwner(base, owner string, now time.Time) int {
	if owner == base {
		removeEmptyRouteDirs(owner)
		return 0
	}
	if lockHeldByLiveProcess(filepath.Join(owner, ".lock"), now) {
		return 0
	}
	if info, err := os.Stat(owner); err == nil && now.Sub(info.ModTime()) < acquireFreshAge {
		return 0
	}
	if root, ok := readWorktreeMarker(owner); ok {
		if _, err := os.Stat(root); err != nil {
			n := countProducts(owner)
			_ = os.RemoveAll(owner)
			return n
		}
	}
	removeEmptyRouteDirs(owner)
	if onlyMarkerLeft(owner) {
		_ = os.RemoveAll(owner)
	}
	return 0
}

// countProducts 递归统计目录内 *.test / *.test.exe 文件数
func countProducts(dir string) int {
	n := 0
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && isTestProduct(d.Name()) {
			n++
		}
		return nil
	})
	return n
}

// isTestProduct 测试二进制产物文件名（*.test / *.test.exe）
func isTestProduct(name string) bool {
	return strings.HasSuffix(name, ".test") || strings.HasSuffix(name, ".test.exe")
}

// removeEmptyRouteDirs 删除目录下已空的 r<数字> 路子目录
func removeEmptyRouteDirs(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !isRouteDirName(e.Name()) {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		if inner, err := os.ReadDir(sub); err == nil && len(inner) == 0 {
			_ = os.Remove(sub)
		}
	}
}

// isRouteDirName 形如 r0、r12 的路子目录名
func isRouteDirName(name string) bool {
	if len(name) < 2 || name[0] != 'r' {
		return false
	}
	for _, c := range name[1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// onlyMarkerLeft 目录里只剩 .worktree / .lock（或已空）
func onlyMarkerLeft(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Name() != worktreeMarkerName && e.Name() != ".lock" {
			return false
		}
	}
	return true
}

// cleanTestbinDir 递归删除 dir 内全部 *.test / *.test.exe（不看 mtime），返回删除数；
// 顶层的非 r<数字> 子目录同样不下降（归 cleanTestbinAll 逐目录处理）
func cleanTestbinDir(dir string) int {
	removed := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != dir && filepath.Dir(path) == dir && !isRouteDirName(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if isTestProduct(d.Name()) && os.Remove(path) == nil {
			removed++
		}
		return nil
	})
	return removed
}

// cleanTestbinAll --clean 的 testbin 侧：模块根目录下共享目录与全部 worktree 目录的产物全删；
// .lock 被存活进程持有的目录跳过；随后按 tidyTestbinOwner 回收目录。显式目录（用户指定位置）
// 只清该目录本身与空的路目录，不把其下无关子目录当 worktree 目录回收。返回删除数
func cleanTestbinAll(base string, explicit bool, now time.Time) int {
	if explicit {
		if lockHeldByLiveProcess(filepath.Join(base, ".lock"), now) {
			return 0
		}
		removed := cleanTestbinDir(base)
		removeEmptyRouteDirs(base)
		return removed
	}
	removed := 0
	for _, owner := range testbinOwners(base) {
		if lockHeldByLiveProcess(filepath.Join(owner, ".lock"), now) {
			continue
		}
		removed += cleanTestbinDir(owner)
		removed += tidyTestbinOwner(base, owner, now)
	}
	return removed
}

// testbinMaxAge 缓存产物清理的超龄线：TESTRUN_TESTBIN_DAYS 天数，缺省 5，
// 0 关闭清理；非法或负值回缺省
func testbinMaxAge(getenv func(string) string) time.Duration {
	days := defaultTestbinDays
	if raw := getenv("TESTRUN_TESTBIN_DAYS"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			days = v
		}
	}
	return time.Duration(days) * 24 * time.Hour
}

// stripLdflags 计算要注入的 -ldflags 值：缺省 "-s -w" 瘦身测试产物；
// TESTRUN_STRIP=0 关闭 strip，但注入了 -o（产物落缓存目录）时仍补 -w。
// 命令行已有 -ldflags（分离或等号形式）时尊重用户，不再注入。
func stripLdflags(getenv func(string) string, injectedO bool, args testArgs) (string, bool) {
	for _, flag := range args.flags {
		if flag == "-ldflags" || strings.HasPrefix(flag, "-ldflags=") {
			return "", false
		}
	}
	if getenv("TESTRUN_STRIP") == "0" {
		if injectedO {
			return "-w", true
		}
		return "", false
	}
	return "-s -w", true
}
