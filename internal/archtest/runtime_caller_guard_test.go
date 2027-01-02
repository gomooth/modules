// runtime.Caller 文件路径白名单守护：本仓构建与测试统一 -trimpath，runtime.Caller 返回的
// 文件路径是模块相对路径（server-api/...），不能用来推仓根或定位文件。只允许「只取 pc →
// 函数名」的用法进白名单；定位仓根一律 cwd 相对或 testhelper.FindProjectRoot()。
package archtest

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

// callerGuardNeedles 守护扫描的字面量：runtime.Caller 与 runtime.Callers（后者经
// runtime.CallersFrames 同样给出模块相对的 Frame.File）
var callerGuardNeedles = [][]byte{[]byte("runtime.Caller("), []byte("runtime.Callers(")}

// callerGuardSkipDir 守护遍历的目录跳过规则：仓根本身不跳；其余点前缀目录（.git、.dist、
// .claude/worktrees 下的工作区副本、.superpowers 等——WalkDir 不看 .gitignore，不跳会把
// 副本当成违规者）与 vendor（下游 vendoring 的三方库用 runtime.Caller 极常见，且模板文件
// 上的修法会撞升级合并）。与 guard_test.go 的全仓遍历约定同口径，不做枚举。
func callerGuardSkipDir(root, path string, d os.DirEntry) bool {
	if path == root {
		return false
	}
	return strings.HasPrefix(d.Name(), ".") || d.Name() == "vendor"
}

func TestCallerGuardSkipDir(t *testing.T) {
	root := "/repo"
	isDir := true
	cases := []struct {
		name string
		path string
		dir  string
		skip bool
	}{
		{"仓根本身不跳", "/repo", "repo", false},
		{"点前缀目录跳过（.git/.dist/.claude）", "/repo/.claude", ".claude", true},
		{"vendor 跳过", "/repo/vendor", "vendor", true},
		{"普通目录不跳", "/repo/internal", "internal", false},
		{"testdata 不跳（守护扫描面）", "/repo/testdata", "testdata", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := fakeDirEntry{name: c.dir, dir: isDir}
			assert.Equal(t, c.skip, callerGuardSkipDir(root, c.path, d))
		})
	}
}

func TestRuntimeCallerFilepathAllowlist(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	allow := map[string]bool{
		"testhelper/setup.go": true, // callerPackage：只取 pc → runtime.FuncForPC().Name()
		// 守护自身含搜索字面量
		"internal/archtest/runtime_caller_guard_test.go": true,
	}

	var offenders []string
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if callerGuardSkipDir(root, path, d) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		for _, needle := range callerGuardNeedles {
			if bytes.Contains(raw, needle) && !allow[rel] {
				offenders = append(offenders, rel)
				break
			}
		}
		return nil
	})
	require.NoError(t, err)
	assert.Empty(t, offenders,
		"runtime.Caller 的文件路径在 -trimpath 下是模块相对路径，不得用于定位（白名单只收只取函数名的用法）")
}

// fakeDirEntry 只带名字与目录位的最小 DirEntry（跳过规则只看这两项）
type fakeDirEntry struct {
	name string
	dir  bool
}

func (f fakeDirEntry) Name() string               { return f.name }
func (f fakeDirEntry) IsDir() bool                { return f.dir }
func (f fakeDirEntry) Type() os.FileMode          { return 0 }
func (f fakeDirEntry) Info() (os.FileInfo, error) { return nil, os.ErrNotExist }
