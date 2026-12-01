package file

import (
	"github.com/gin-gonic/gin"
)

// Register 管理端文件域路由分组（收面壳传入的受保护组；
// spec 见 .ai-docs/superpowers/specs/2026-11-28-face-router-cohesion-design.md）。
func Register(router gin.IRouter) {
	api := Controller{}

	ra := router.Group("/files")
	{
		ra.POST("/by-simple/:genre/:business", api.UploadPublic)
		ra.POST("/by-base64/:genre/:business", api.UploadPublicBase64)

		// 分块上传
		// 配合 npm install huge-uploader --save 食用
		// https://www.npmjs.com/package/huge-uploader
		ra.POST("/by-chunk/:genre/:business", api.UploadPublicChunk)
	}
}
