package file

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/gomooth/pkg/storage"
	"github.com/gomooth/utils/fsutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/internal/global"
	"server-api/shared/ecode"
)

type Service struct{}

func (s *Service) UploadPublic(ctx context.Context, in *UploadRequest) (string, string, error) {
	if err := in.Validate(); nil != err {
		return "", "", xerror.NewXCode(xcode.RequestParamError, err.Error())
	}

	ext := strings.ToLower(path.Ext(in.File.Filename))
	name := strings.ToLower(fmt.Sprintf("%s%s", s.makeFilename(), ext))

	now := time.Now()
	store := storage.Public()

	switch in.Business {
	case "articles", "icons", "banners":
		store = store.AppendDir(in.Business)
	default:
		return "", "", xerror.New("不支持的上传业务")
	}

	store = store.AppendDir(in.Genre, now.Format("2006"), now.Format("01")).
		SetName(name)

	dir, err := store.Dir()
	if err != nil {
		return "", "", xerror.WrapWithXCode(err, ecode.ErrorFileUpload)
	}
	_ = os.MkdirAll(dir, os.ModePerm)

	filePath, err := store.Path()
	if err != nil {
		return "", "", xerror.WrapWithXCode(err, ecode.ErrorFileUpload)
	}

	url, err := store.URLWithHost(global.Config().Server.Resource.Host)
	if err != nil {
		return "", "", xerror.WrapWithXCode(err, ecode.ErrorFileUpload)
	}

	return filePath, url, nil
}

func (s *Service) UploadPublicBase64(ctx context.Context, in *Base64Request) (string, error) {
	if err := in.Validate(); nil != err {
		return "", xerror.NewXCode(xcode.RequestParamError, err.Error())
	}

	ext := strings.ToLower(path.Ext(in.Filename))
	// pictures 编码恒 jpeg：扩展名与实际字节一致（.png 扩展名装 JPEG 字节
	// 是格式错位——消费方按扩展名解类型必错）
	if in.Genre == "pictures" {
		ext = ".jpg"
	}
	name := strings.ToLower(fmt.Sprintf("%s%s", s.makeFilename(), ext))

	now := time.Now()
	store := storage.Public()

	switch in.Business {
	case "articles", "icons", "banners":
		store = store.AppendDir(in.Business)
	default:
		return "", xerror.New("不支持的上传业务")
	}

	store = store.AppendDir(in.Genre, now.Format("2006"), now.Format("01")).
		SetName(name)

	dir, err := store.Dir()
	if err != nil {
		return "", xerror.WrapWithXCode(err, ecode.ErrorFileUpload)
	}
	_ = os.MkdirAll(dir, os.ModePerm)

	switch in.Genre {
	case "pictures":
		ib, err := base64.StdEncoding.DecodeString(in.Data)
		if nil != err {
			return "", xerror.WrapWithXCode(err, ecode.ErrorFileInvalid)
		}

		img, _, err := image.Decode(bytes.NewBuffer(ib))
		if nil != err {
			return "", xerror.WrapWithXCode(err, ecode.ErrorFileInvalid)
		}

		filePath, pathErr := store.Path()
		if pathErr != nil {
			return "", xerror.WrapWithXCode(pathErr, ecode.ErrorFileUpload)
		}
		out, err := os.Create(filePath)
		if nil != err {
			return "", xerror.WrapWithXCode(err, ecode.ErrorFileSave)
		}
		defer func() {
			_ = out.Close()
		}()

		if err := jpeg.Encode(out, img, &jpeg.Options{Quality: 100}); nil != err {
			return "", xerror.WrapWithXCode(err, ecode.ErrorFileSave)
		}
	default:
		// 非 pictures 的 Base64 上传未实现——显式拒绝（曾不落盘仍返回
		// URL；request 层 Validate 挡常规路径，此处护绕过 Validate 的
		// service 直调方）
		return "", xerror.NewXCode(ecode.ErrorFileInvalid)
	}

	url, err := store.URLWithHost(global.Config().Server.Resource.Host)
	if err != nil {
		return "", xerror.WrapWithXCode(err, ecode.ErrorFileUpload)
	}
	return url, nil
}

func (s *Service) PrepareChunk(ctx context.Context, in *ChunkRequest) (string, error) {
	if err := in.Validate(); nil != err {
		return "", xerror.NewXCode(xcode.RequestParamError, err.Error())
	}

	tmpStore := storage.Temp()

	switch in.Business {
	case "articles", "icons", "banners":
		tmpStore = tmpStore.AppendDir(in.Business)
	default:
		return "", xerror.New("不支持的上传业务")
	}

	chunkName := fmt.Sprintf("chunk-%d", in.ChunkNumber)
	tmpStore = tmpStore.AppendDir(in.Genre, strconv.Itoa(in.FileId)).SetName(chunkName)

	tmpDir, err := tmpStore.Dir()
	if err != nil {
		return "", xerror.WrapWithXCode(err, ecode.ErrorFileUpload)
	}
	_ = os.MkdirAll(tmpDir, os.ModePerm)

	tmpPath, err := tmpStore.Path()
	if err != nil {
		return "", xerror.WrapWithXCode(err, ecode.ErrorFileUpload)
	}

	return tmpPath, nil
}

// maxMergedFileSize 分块合并后的文件大小上限（200MiB）：合并前逐块累加
// 预判，超限即拒绝、目标文件不落盘。声明为变量供测试调小。
var maxMergedFileSize int64 = 200 << 20

func (s *Service) FinalizeChunk(ctx context.Context, in *ChunkRequest) (*ChunkResponse, error) {
	res := &ChunkResponse{
		Over: false,
		Url:  "",
	}

	idx := in.ChunkNumber
	total := in.ChunksTotal
	if idx != total-1 {
		return res, nil
	}

	now := time.Now()
	store := storage.Public()
	tmpStore := storage.Temp()

	switch in.Business {
	case "articles", "icons", "banners":
		store = store.AppendDir(in.Business)
		tmpStore = tmpStore.AppendDir(in.Business)
	default:
		return nil, xerror.New("不支持的上传业务")
	}

	tmpStore = tmpStore.AppendDir(in.Genre, strconv.Itoa(in.FileId))
	tmpDir, err := tmpStore.Dir()
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorFileUpload)
	}

	// 合并前校验，先于目标文件的创建：块须齐全（末块可能先于其他块到达，
	// 缺块时客户端补齐后重发末块即可），且总大小不得超过上限
	chunkNameFormat := "chunk-%d"
	var mergedSize int64
	for i := range total {
		info, statErr := os.Stat(path.Join(tmpDir, fmt.Sprintf(chunkNameFormat, i)))
		if statErr != nil {
			return nil, xerror.NewXCode(ecode.ErrorFileInvalid, "分块未上传完整")
		}
		mergedSize += info.Size()
	}
	if mergedSize > maxMergedFileSize {
		return nil, xerror.NewXCode(ecode.ErrorFileInvalid, "合并后的文件超出大小上限")
	}

	ext := strings.ToLower(path.Ext(in.File.Filename))
	name := strings.ToLower(fmt.Sprintf("%s%s", s.makeFilename(), ext))

	store = store.AppendDir(in.Genre, now.Format("2006"), now.Format("01")).
		SetName(name)

	storeDir, dirErr := store.Dir()
	if dirErr != nil {
		return nil, xerror.WrapWithXCode(dirErr, ecode.ErrorFileUpload)
	}
	_ = os.MkdirAll(storeDir, os.ModePerm)

	storePath, pathErr := store.Path()
	if pathErr != nil {
		return nil, xerror.WrapWithXCode(pathErr, ecode.ErrorFileUpload)
	}
	fd, err := os.OpenFile(storePath, os.O_WRONLY|os.O_CREATE, 0666)
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorFileSave)
	}
	defer func() {
		_ = fd.Close()
	}()

	for i := range total {
		chunkName := fmt.Sprintf(chunkNameFormat, i)
		tmpFile := path.Join(tmpDir, chunkName)
		err := fsutil.BlockRead(tmpFile, func(data []byte) error {
			_, err := fd.Write(data)
			return err
		})
		if nil != err {
			// 半截产物对调用方无用——删除后返回，对外目录不留残缺文件
			_ = os.Remove(storePath)
			return nil, xerror.WrapWithXCode(err, ecode.ErrorFileSave)
		}
	}

	_ = os.RemoveAll(tmpDir)

	res.Over = true
	url, urlErr := store.URLWithHost(global.Config().Server.Resource.Host)
	if urlErr != nil {
		return nil, xerror.WrapWithXCode(urlErr, ecode.ErrorFileUpload)
	}
	res.Url = url

	return res, nil
}

func (s *Service) makeFilename() string {
	// idgen 十六进制形态（全局进程单例，保证唯一——替代 md5+rand 的
	// 概率唯一）
	return fmt.Sprintf("%x", global.IDGen().Next())
}
