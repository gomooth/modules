package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestResolveStartupEnv_Priority 环境标识三级优先级：旗标 > 环境变量 >
// 配置文件。各入参去首尾空白后非空才命中，按序取首个命中；全部落空为
// none 且按生产形态归类（EnvUnrecognized）。
func TestResolveStartupEnv_Priority(t *testing.T) {
	tests := []struct {
		name       string
		flagVal    string
		prefixEnv  string
		fileVal    string
		wantValue  string
		wantKind   EnvKind
		wantSource string
	}{
		{"旗标命中优先", "prod", "local", "test", "prod", EnvProd, "flag"},
		{"旗标为空取环境变量", "", "local", "test", "local", EnvLocal, "env"},
		{"前两级为空取配置文件", "", "", "test", "test", EnvTest, "file"},
		{"全部空白落空", " ", "", "", "", EnvUnrecognized, "none"},
		{"命中值去空白并归一化归类", " production ", "", "", "production", EnvProd, "flag"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveStartupEnv(tc.flagVal, tc.prefixEnv, tc.fileVal)
			assert.Equal(t, tc.wantValue, got.Value)
			assert.Equal(t, tc.wantKind, got.Kind)
			assert.Equal(t, tc.wantSource, got.Source)
		})
	}
}

// TestEnvResolution_Profile 环境归类到档位名：prod/local/test 三态返回同名
// 档位，未识别返回空串。
func TestEnvResolution_Profile(t *testing.T) {
	assert.Equal(t, "prod", (EnvResolution{Kind: EnvProd}).Profile())
	assert.Equal(t, "local", (EnvResolution{Kind: EnvLocal}).Profile())
	assert.Equal(t, "test", (EnvResolution{Kind: EnvTest}).Profile())
	assert.Equal(t, "", (EnvResolution{Kind: EnvUnrecognized}).Profile())
}

// TestEnvKey_CustomPrefix 覆盖变量前缀：前缀选择变量非空时生效，纯空白回退
// 缺省前缀 QST。
func TestEnvKey_CustomPrefix(t *testing.T) {
	t.Setenv("QST_ENV_PREFIX", "DEPLOYX")
	assert.Equal(t, "DEPLOYX_APP_ENV", EnvKey(EnvSuffixAppEnv))

	t.Setenv("QST_ENV_PREFIX", "  ")
	assert.Equal(t, "QST_APP_ENV", EnvKey(EnvSuffixAppEnv))
}

// TestKnownEnvValues 合法取值表的只读访问：与表一一对应（每个取值都能归类、
// 表里没有的不出现）且字母序稳定——供别处对拍，不得返还可写底表。
func TestKnownEnvValues(t *testing.T) {
	got := KnownEnvValues()

	assert.Equal(t, []string{"local", "localhost", "prod", "production", "qa", "test"}, got)
	for _, v := range got {
		assert.NotEqual(t, EnvUnrecognized, EnvClass(v), "访问器给出的取值 %q 应可归类", v)
	}
	got[0] = "mutated"
	assert.Equal(t, "local", KnownEnvValues()[0], "访问器应返回副本，改返回值不得污染取值表")
}
