package file

import (
	"encoding/base64"

	"mime/multipart"
	"path"
	"strings"

	"github.com/gomooth/xerror"
)

type UploadRequest struct {
	Genre    string // 文件类型
	Business string // 业务类型

	Params map[string]any // 业务参数

	File *multipart.FileHeader
}

func (in *UploadRequest) Validate() error {
	if in.File == nil {
		return xerror.New("请选择上传文件")
	}
	if err := validateUploadBusiness(in.Business); err != nil {
		return err
	}

	return validateUploadType(in.Genre, in.File.Filename)
}

// validateUploadBusiness 路径参数 :business 是对外静态目录的一级子目录，白名单之外的取值在请求层拒绝。
func validateUploadBusiness(business string) error {
	switch business {
	case "articles", "icons", "banners":
		return nil
	default:
		return xerror.New("不支持的上传业务")
	}
}

// validateUploadType 文件类型与扩展名白名单：简单上传与分块上传共用（分块
// 通道曾缺这一道——任意类型、任意扩展名都能经合并落进对外静态目录）。
func validateUploadType(genre, filename string) error {
	ext := strings.ToLower(path.Ext(filename))

	switch genre {
	case "pictures":
		if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".gif" {
			return xerror.New("图片格式不对")
		}
	case "videos":
		if ext != ".mp4" {
			return xerror.New("视频格式不对")
		}
	case "attachments":
		if ext != ".docx" && ext != ".doc" &&
			ext != ".xlsx" && ext != ".xls" &&
			ext != ".pptx" && ext != ".ppt" &&
			ext != ".pdf" {
			return xerror.New("附件仅支持：word, excel, ppt, pdf")
		}
	default:
		return xerror.New("不支持的上传类型")
	}

	return nil
}

type Base64Request struct {
	Genre    string // 文件类型
	Business string // 业务类型

	Filename string         `json:"filename"` // 文件名
	Format   string         `json:"format"`   // 文件格式
	Params   map[string]any `json:"params"`   // 业务参数
	Data     string         `json:"data"`     // Base64 内容
}

// base64MaxDecodedBytes base64 通道解码尺寸上限（10MiB）：无上限时一张
// 解压炸弹图即可打满内存（AdminGuard 保护面内的风险收敛）。
const base64MaxDecodedBytes = 10 << 20

func (in *Base64Request) Validate() error {
	if len(in.Filename) == 0 {
		return xerror.New("文件名 不能为空")
	}
	if len(in.Format) == 0 {
		return xerror.New("文件格式 不能为空")
	}
	if len(in.Data) == 0 {
		return xerror.New("base64 内容不能为空")
	}
	// 解码后尺寸上限（零解码预判，拒绝先于内存分配）：DecodedLen 按满组
	// 估算，实际字节数 = DecodedLen - 尾部 padding 数（d%3==1/2 形态高估
	// 1~2 字节）——扣 padding 后恰为实际值，边界内合法载荷不误拒
	if n := len(in.Data); base64.StdEncoding.DecodedLen(n)-base64TailPadding(in.Data) > base64MaxDecodedBytes {
		return xerror.New("base64 内容超出尺寸上限（10MiB）")
	}
	if err := validateUploadBusiness(in.Business); err != nil {
		return err
	}

	switch in.Genre {
	case "pictures":
		if !strings.HasPrefix(in.Format, "image/") {
			return xerror.New("图片格式不对")
		}
	default:
		return xerror.New("不支持的上传类型")
	}

	return nil
}

type ChunkRequest struct {
	Genre    string // 文件类型
	Business string // 业务类型

	Params map[string]any // 业务参数

	File *multipart.FileHeader

	FileId      int
	ChunksTotal int
	ChunkNumber int
}

// maxChunkCount 单次上传的分块数上限（总块数取自请求头，须封顶）。
const maxChunkCount = 100

// Validate 分块参数校验。块编号从 0 起：首块为 0、末块为 ChunksTotal-1
// （与前端库 huge-uploader 的约定一致），合并也按 chunk-0 起逐块读取。
func (in *ChunkRequest) Validate() error {
	if in.File == nil {
		return xerror.New("请选择上传文件")
	}
	if err := validateUploadBusiness(in.Business); err != nil {
		return err
	}

	if in.FileId == 0 ||
		in.ChunksTotal < 1 || in.ChunksTotal > maxChunkCount ||
		in.ChunkNumber < 0 || in.ChunkNumber >= in.ChunksTotal {
		return xerror.New("分块参数错误")
	}

	return validateUploadType(in.Genre, in.File.Filename)
}

// base64TailPadding 尾部 padding 字符数（合法 StdEncoding 为 0~2；畸形
// 输入的估值偏差由下游 DecodeString 校验兜底——尺寸闸只求不误拒边界）。
func base64TailPadding(data string) int {
	n := len(data)
	if n == 0 || n%4 != 0 {
		return 0
	}
	pad := 0
	if data[n-1] == '=' {
		pad++
	}
	if pad == 1 && n >= 4 && data[n-2] == '=' {
		pad++
	}
	return pad
}
