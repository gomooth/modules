package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestEnvClass 环境标识归类：大小写不敏感查合法取值表；未配置、空串与
// 不在表内的取值（拼错、带空白）一律归为未识别。
func TestEnvClass(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want EnvKind
	}{
		{"prod", EnvProd},
		{"Production", EnvProd},
		{"local", EnvLocal},
		{"Localhost", EnvLocal},
		{"test", EnvTest},
		{"QA", EnvTest},
		{"", EnvUnrecognized},
		{"dev", EnvUnrecognized},
		{"staging", EnvUnrecognized},
		{"prodn", EnvUnrecognized},
		{" prod", EnvUnrecognized},
	} {
		assert.Equal(t, tc.want, EnvClass(tc.env), "env=%q", tc.env)
	}
}

// TestEnvKindProdForm 生产形态判定：只有显式识别为本地或测试才不是生产形态。
func TestEnvKindProdForm(t *testing.T) {
	assert.False(t, EnvLocal.ProdForm())
	assert.False(t, EnvTest.ProdForm())
	assert.True(t, EnvProd.ProdForm())
	assert.True(t, EnvUnrecognized.ProdForm())
}

// TestKnownEnvsSingleAuthority 合法取值表钉死：环境判定与出厂密钥拦截共用
// 这一份，增删取值必须有意识地改这里。
func TestKnownEnvsSingleAuthority(t *testing.T) {
	assert.Equal(t, map[string]EnvKind{"prod": EnvProd, "production": EnvProd, "local": EnvLocal, "localhost": EnvLocal, "test": EnvTest, "qa": EnvTest}, knownEnvs)
}
