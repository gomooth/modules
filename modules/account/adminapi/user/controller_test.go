package user

import (
	"testing"

	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"github.com/stretchr/testify/assert"

	moecode "server-api/modules/account/internal/ecode"
)

func TestValidateErrPassthroughBusinessCode(t *testing.T) {
	// 已携带业务码的错误原样透传；普通语法错误折通用参数码
	business := xerror.NewXCode(moecode.UserEmailInvalid)
	assert.True(t, xerror.IsXCode(validateErr(business), moecode.UserEmailInvalid))
	assert.True(t, xerror.IsXCode(validateErr(xerror.New("帐号不能为空")), xcode.RequestParamError))
}
