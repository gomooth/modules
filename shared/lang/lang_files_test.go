package lang

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLangFilesUnder 验证模块语言文件发现：只匹配 <base>/<模块>/langs/*.json
// （终审 Important #5：模块 i18n 文案随模块走）。
func TestLangFilesUnder(t *testing.T) {
	base := t.TempDir()

	require.NoError(t, os.MkdirAll(filepath.Join(base, "m1", "langs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(base, "m1", "langs", "zh-CN.json"), []byte(`{}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(base, "m1", "langs", "en-US.json"), []byte(`{}`), 0o644))

	// 非 langs 目录与模块内其他文件不匹配
	require.NoError(t, os.MkdirAll(filepath.Join(base, "m2", "other"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(base, "m2", "other", "x.json"), []byte(`{}`), 0o644))

	files := langFilesUnder(base)
	assert.Len(t, files, 2)

	assert.Empty(t, langFilesUnder(filepath.Join(base, "none")))
}

// TestLangFilesAt 验证通用词条目录发现：只匹配 <dir>/*.json（i18n_flag.md
// 类非 json 不吞），目录不存在返回空。
func TestLangFilesAt(t *testing.T) {
	dir := t.TempDir()

	require.NoError(t, os.WriteFile(filepath.Join(dir, "zh-CN.json"), []byte(`{}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "en-US.json"), []byte(`{}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "i18n_flag.md"), []byte(`x`), 0o644))

	files := langFilesAt(dir)
	assert.Len(t, files, 2)

	assert.Empty(t, langFilesAt(filepath.Join(dir, "none")))
}
