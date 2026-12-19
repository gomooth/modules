package bootstrap

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestParam_MainConfigFiles -conf 多主文件清单：按逗号切分、去首尾空白并
// 丢弃空白项；全空（含未配置）返回单元素空串——空串交由 GetConfigFilename
// 解析缺省路径 storage/config/config.toml。
func TestParam_MainConfigFiles(t *testing.T) {
	assert.Equal(t, []string{""}, Param{}.MainConfigFiles())
	assert.Equal(t, []string{"a.toml"}, Param{ConfigFilename: "a.toml"}.MainConfigFiles())
	assert.Equal(t, []string{"a.toml", "b.toml"}, Param{ConfigFilename: " a.toml , b.toml "}.MainConfigFiles())
}
