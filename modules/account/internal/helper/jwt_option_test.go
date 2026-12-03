package helper

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"server-api/internal/global"
)

func TestAccessTokenTTLFromConfig(t *testing.T) {
	orig := global.Config().App.AccessTokenTTL
	t.Cleanup(func() {
		global.Config().App.AccessTokenTTL = orig
		ResetAccessTokenTTLForTest()
	})

	ResetAccessTokenTTLForTest()
	global.Config().App.AccessTokenTTL = 900
	assert.Equal(t, 15*time.Minute, AccessTokenTTL(), "配置值应生效")

	global.Config().App.AccessTokenTTL = 60
	assert.Equal(t, 15*time.Minute, AccessTokenTTL(), "启动期定形后改配置不应生效（改后需重启）")

	for _, v := range []int{0, -5} {
		ResetAccessTokenTTLForTest()
		global.Config().App.AccessTokenTTL = v
		assert.Equal(t, 30*time.Minute, AccessTokenTTL(), "access_token_ttl=%d 应回落缺省 30 分钟", v)
	}
}
