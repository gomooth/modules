package roles

import (
	"github.com/gomooth/xerror"

	"server-api/modules/rbac/internal/ecode"
)

var (
	errTitleInvalid     = xerror.NewXCode(ecode.RoleTitleInvalid)
	errStateInvalid     = xerror.NewXCode(ecode.RoleStateInvalid)
	errDataScopeInvalid = xerror.NewXCode(ecode.RoleDataScopeInvalid)
)
