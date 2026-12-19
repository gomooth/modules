package main

import (
	"flag"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
)

// TestEnvFlagHelpListsKnownEnvs `-env` 帮助文案须列出环境标识合法取值表的
// 每个取值：文案是手抄的分组形态，取值表增删而文案未跟即红——部署者从
// `-h` 看到的合法值与启动校验的单一权威不得漂移。
func TestEnvFlagHelpListsKnownEnvs(t *testing.T) {
	for _, v := range config.KnownEnvValues() {
		assert.Contains(t, envFlagUsage, v, "-env 帮助文案应列出合法取值 %q", v)
	}
}

// TestConfFlagHelpMentionsPubKeyAndAllowHTTP 远程配置两旗标的帮助文案与默认值：
// 公钥旗标须点明验签算法（ed25519）与格式，http 放行旗标须带不安全警示——
// 部署者从 `-h` 看到的安全语义不得含糊；缺省必须是不验签、不放行（安全缺省）。
func TestConfFlagHelpMentionsPubKeyAndAllowHTTP(t *testing.T) {
	registerFlags()

	pub := flag.Lookup("conf-pubkey")
	require.NotNil(t, pub, "-conf-pubkey 旗标应已注册")
	assert.Contains(t, pub.Usage, "ed25519", "-conf-pubkey 帮助文案应点明验签算法")
	assert.Empty(t, pub.DefValue, "-conf-pubkey 缺省不验签")

	allow := flag.Lookup("conf-allow-http")
	require.NotNil(t, allow, "-conf-allow-http 旗标应已注册")
	assert.Contains(t, allow.Usage, "insecure", "-conf-allow-http 帮助文案应带不安全警示")
	assert.Equal(t, "false", allow.DefValue, "-conf-allow-http 缺省不放行")
}
