package versions

import (
	"github.com/gin-gonic/gin"

	svc "server-api/modules/system/internal/service/admin/versions"
	"server-api/shared/lang"
)

// Controller 版本信息域控制器。
type Controller struct{}

// Current 当前构建版本信息（受保护：管理端 JWT+RoleSuper）。
func (c *Controller) Current(ctx *gin.Context) {
	rru := lang.NewResponse(ctx, true)
	res, err := new(svc.Service).Current(ctx.Request.Context())
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Retrieve(res)
}
