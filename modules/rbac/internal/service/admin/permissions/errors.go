package permissions

import (
	"github.com/gomooth/xerror"

	"server-api/modules/rbac/internal/ecode"
)

var (
	errTitleInvalid = xerror.NewXCode(ecode.PermissionTitleInvalid)
	errStateInvalid = xerror.NewXCode(ecode.PermissionStateInvalid)
)
