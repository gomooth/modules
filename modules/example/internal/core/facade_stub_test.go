// facade 替身缝范本：包级 account.Facade var 即测试替身换点，
// 换入 stub 后 runCommon 不触 DB。内部测试包（package core）：runCommon 为
// 包内私有符号，外部测试包不可见，故随业务体落 internal/core 独立成文件。
package core

import (
	"context"
	"testing"

	"github.com/gin-gonic/gin"
	fwmod "github.com/gomooth/framework/module"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/modules/account"
)

// TestRunCommonWithFacadeStub facade 替身缝验证（包级 var 即
// 测试替身点）：换入 stub 后 runCommon 不触 DB，调用被记录。
func TestRunCommonWithFacadeStub(t *testing.T) {
	stub := &facadeStub{}
	old := account.Facade
	account.Facade = stub
	t.Cleanup(func() { account.Facade = old })

	require.NoError(t, runCommon(context.Background()))
	assert.Equal(t, []int64{1}, stub.ids)
}

type facadeStub struct {
	fwmod.Facade // 封印基座：替身身份与真实实现同源

	ids []int64
}

func (s *facadeStub) UserBriefs(_ context.Context, ids ...int64) ([]account.UserBrief, error) {
	s.ids = append(s.ids, ids...)
	return []account.UserBrief{{ID: 1, Nickname: "stub"}}, nil
}
func (s *facadeStub) HasAnyRole(_ context.Context, _ int64, _ ...string) (bool, error) {
	return false, nil
}
func (s *facadeStub) RoleName(_ uint8) string { return "user" }

// UserGuard 鉴权组合件工厂（替身返回空链：runCommon 类用例不挂路由）。
// AdminGuard/OpenapiAuth/OpenapiAuthWithoutSign/ParseOpenAPP 同替身语义。
func (s *facadeStub) UserGuard() []gin.HandlerFunc              { return nil }
func (s *facadeStub) AdminGuard() []gin.HandlerFunc             { return nil }
func (s *facadeStub) OpenapiAuth() []gin.HandlerFunc            { return nil }
func (s *facadeStub) OpenapiAuthWithoutSign() []gin.HandlerFunc { return nil }
func (s *facadeStub) ParseOpenAPP(_ context.Context) (account.OpenAPPBrief, error) {
	return account.OpenAPPBrief{}, nil
}
