package menus

import (
	"github.com/gomooth/xerror"

	"server-api/modules/rbac/internal/ecode"
)

var (
	errTitleInvalid    = xerror.NewXCode(ecode.MenuTitleInvalid)
	errStateInvalid    = xerror.NewXCode(ecode.MenuStateInvalid)
	errMenuTypeInvalid = xerror.NewXCode(ecode.MenuTypeInvalid)
)
