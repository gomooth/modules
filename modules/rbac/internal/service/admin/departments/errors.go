package departments

import (
	"github.com/gomooth/xerror"

	"server-api/modules/rbac/internal/ecode"
)

var (
	errTitleInvalid       = xerror.NewXCode(ecode.DeptTitleInvalid)
	errStateInvalid       = xerror.NewXCode(ecode.DeptStateInvalid)
	errDeptPrimaryInvalid = xerror.NewXCode(ecode.DeptPrimaryInvalid)
)
