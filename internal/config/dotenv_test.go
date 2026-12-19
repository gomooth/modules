package config

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseDotenv_Basic(t *testing.T) {
	input := "A=1\nexport B = two\nC=\"q\"\nD='lit'\n# c\n\nE=v # trail\n"

	got, err := ParseDotenv(strings.NewReader(input))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"A": "1",
		"B": "two",
		"C": "q",
		"D": "lit",
		"E": "v",
	}, got)
}

func TestParseDotenv_EscapesInDoubleQuotes(t *testing.T) {
	// 内容为字面量：A="x\"y\\z\n"——双引号内 \" 还原为 "、\\ 还原为 \、\n 还原为换行
	got, err := ParseDotenv(strings.NewReader(`A="x\"y\\z\n"`))
	require.NoError(t, err)
	assert.Equal(t, "x\"y\\z\n", got["A"])
}

func TestParseDotenv_QuotedThenInlineComment(t *testing.T) {
	// 引号值先配对闭合引号取值，闭合引号之后的行内注释与尾随空白一律忽略
	got, err := ParseDotenv(strings.NewReader("A=\"x\" # trail\nB='y' # c\nC=\"p\\\"q\" # z\n"))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"A": "x",
		"B": "y",
		"C": "p\"q",
	}, got)
}

func TestParseDotenv_HashInsideValueKept(t *testing.T) {
	// # 前无空格不构成行内注释，值原样保留
	got, err := ParseDotenv(strings.NewReader("U=https://x/#f\n"))
	require.NoError(t, err)
	assert.Equal(t, "https://x/#f", got["U"])
}

func TestParseDotenv_CRLF(t *testing.T) {
	got, err := ParseDotenv(strings.NewReader("A=1\r\nB=2\r\n"))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"A": "1", "B": "2"}, got)
	assert.NotContains(t, got["A"], "\r")
	assert.NotContains(t, got["B"], "\r")
}

func TestParseDotenv_RejectsMalformed(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		contains string
	}{
		{name: "行内无等号", input: "AFTER\n", contains: "缺少 ="},
		{name: "变量名以数字开头", input: "1A=x\n", contains: "非法变量名"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseDotenv(strings.NewReader(tc.input))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.contains)
		})
	}
}

func TestParseDotenv_StripsBOM(t *testing.T) {
	// 首行带 UTF-8 BOM（部分 Windows 编辑器落盘形态）：剥掉后首行变量名照常识别
	got, err := ParseDotenv(strings.NewReader("\xEF\xBB\xBFA=1\nB=2\n"))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"A": "1", "B": "2"}, got)
}

func TestParseDotenv_UnclosedQuoteFallsBackToUnquoted(t *testing.T) {
	// 引号未闭合时按无引号规则处理：开头的引号是值的一部分
	got, err := ParseDotenv(strings.NewReader("A=\"x\n"))
	require.NoError(t, err)
	assert.Equal(t, "\"x", got["A"])
}

func TestLoadDotenv_MissingFileIsNil(t *testing.T) {
	got, err := LoadDotenv(t.TempDir() + "/.env.not-exist")
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestLoadDotenv_ReadsFile(t *testing.T) {
	path := t.TempDir() + "/.env"
	require.NoError(t, os.WriteFile(path, []byte("A=1\nB=\"two\"\n"), 0o600))

	got, err := LoadDotenv(path)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"A": "1", "B": "two"}, got)
}
