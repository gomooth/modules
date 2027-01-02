package file

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/utils/valutil"
	"github.com/gomooth/xerror"

	"server-api/modules/account/internal/helper"
	svc "server-api/modules/account/internal/service/admin/file"
	"server-api/shared/ecode"
)

// Controller 管理端文件上传域控制器。
type Controller struct{}

// UploadPublic 上传公开可访问文件（multipart 表单直传）。
func (c *Controller) UploadPublic(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	file, _ := ctx.FormFile("file")

	in := svc.UploadRequest{
		Genre:    ctx.Param("genre"),
		Business: ctx.Param("business"),
		File:     file,
	}

	targetPath, url, err := new(svc.Service).UploadPublic(ctx.Request.Context(), &in)
	if nil != err {
		rru.WithError(err)
		return
	}

	if err := ctx.SaveUploadedFile(in.File, targetPath); nil != err {
		rru.WithError(xerror.WrapWithXCode(err, ecode.ErrorFileSave))
		return
	}

	rru.Retrieve(&svc.UploadEntity{URL: url})
}

// UploadPublicBase64 上传 Base64 编码的公开可访问文件。
func (c *Controller) UploadPublicBase64(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	var in svc.Base64Request
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(err)
		return
	}

	in.Genre = ctx.Param("genre")
	in.Business = ctx.Param("business")
	url, err := new(svc.Service).UploadPublicBase64(ctx.Request.Context(), &in)
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Retrieve(&svc.UploadEntity{URL: url})
}

// UploadPublicChunk 分块上传公开可访问文件（准备临时片、逐片落盘、服务端合批）。
func (c *Controller) UploadPublicChunk(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	if err := ctx.Request.ParseMultipartForm(10 << 20); err != nil {
		rru.WithError(xerror.New("分块文件太大"))
		return
	}

	file, _ := ctx.FormFile("file")

	in := svc.ChunkRequest{
		Genre:       ctx.Param("genre"),
		Business:    ctx.Param("business"),
		Params:      nil,
		File:        file,
		FileId:      valutil.Int(ctx.GetHeader("uploader-file-id")),
		ChunksTotal: valutil.Int(ctx.GetHeader("uploader-chunks-total")),
		ChunkNumber: valutil.Int(ctx.GetHeader("uploader-chunk-number")),
	}

	s := new(svc.Service)

	tempPath, err := s.PrepareChunk(ctx.Request.Context(), &in)
	if nil != err {
		rru.WithError(err)
		return
	}

	if err := ctx.SaveUploadedFile(in.File, tempPath); nil != err {
		rru.WithError(xerror.WrapWithXCode(err, ecode.ErrorFileSave))
		return
	}

	res, err := s.FinalizeChunk(ctx.Request.Context(), &in)
	if nil != err {
		rru.WithError(err)
		return
	}

	rru.Retrieve(res)
}
