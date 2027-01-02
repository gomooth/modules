package file

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"mime/multipart"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gomooth/pkg/storage"
	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/shared/ecode"
	"server-api/testhelper"
)

var hexNamePattern = regexp.MustCompile(`^[0-9a-f]+$`)

// TestMakeFilenameUniqueAndHex 文件名生成：idgen 十六进制形态、连续两次
// 不同（概率唯一→保证唯一）。
func TestMakeFilenameUniqueAndHex(t *testing.T) {
	require.NoError(t, global.InitIDGen(1))
	t.Cleanup(func() { global.ResetIDGenForTest() })

	s := &Service{}
	first := s.makeFilename()
	second := s.makeFilename()

	assert.Regexp(t, hexNamePattern, first, "文件名应为 idgen 十六进制形态")
	assert.Regexp(t, hexNamePattern, second)
	assert.NotEqual(t, first, second, "连续生成不应重名")
}

// SECTION: Base64 上传格式一致性（编码恒 jpeg，扩展名/类型须诚实）

// png1x1B64 动态生成的 1x1 PNG Base64（std image/png 编码，保证可解码）。
func png1x1B64(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// TestUploadPublicBase64PngGetsJpgExtension pictures 编码恒 jpeg：URL 扩展
// 名与落盘字节须与实际格式一致（曾保留 .png 扩展名装 JPEG 字节）。
func TestUploadPublicBase64PngGetsJpgExtension(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	t.Chdir(root) // storage 根为 CWD 相对路径，锚到仓根统一落盘位

	require.NoError(t, global.InitIDGen(1)) // 文件名 idgen 依赖（纯单测形态自初始化）
	url, err := new(Service).UploadPublicBase64(context.Background(), &Base64Request{
		Genre:    "pictures",
		Business: "articles",
		Filename: "logo.png",
		Format:   "image/png",
		Data:     png1x1B64(t),
	})
	require.NoError(t, err)
	require.True(t, strings.HasSuffix(url, ".jpg"),
		"URL 扩展名应为 .jpg（编码恒 jpeg——.png 装 JPEG 字节是格式错位）")

	// 落盘断言：URL = /{storageRoot}/{business}/.../{name}（public 段不暴露
	// 到 URL），磁盘路径补回
	rel := strings.TrimPrefix(url, global.Config().Server.Resource.Host)
	rel = strings.TrimPrefix(rel, "/storage/")
	disk := filepath.Join("storage", "public", rel)
	body, err := os.ReadFile(disk)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(body), 3)
	require.Equal(t, []byte{0xFF, 0xD8, 0xFF}, body[:3], "落盘字节应为 JPEG 魔数")

	t.Cleanup(func() { _ = os.Remove(disk) })
}

// TestUploadPublicBase64NonPicturesRejected 非图片 Base64 上传必须显式
// 报错（曾经不落盘仍返回 URL——调用方拿到指向不存在文件的地址）。
func TestUploadPublicBase64NonPicturesRejected(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	t.Chdir(root)

	require.NoError(t, global.InitIDGen(1))
	_, err = new(Service).UploadPublicBase64(context.Background(), &Base64Request{
		Genre:    "videos",
		Business: "articles",
		Filename: "clip.mp4",
		Format:   "image/png",
		Data:     base64.StdEncoding.EncodeToString([]byte("fake-mp4")),
	})
	require.Error(t, err, "非 pictures 的 Base64 上传应显式报错（不得返回未写入的 URL）")
}

// TestBase64RequestSizeLimit base64 通道解码尺寸上限（10MB）：解码后
// 超限即拒绝——无上限时一张解压炸弹图可打满内存（AdminGuard 保护面内
// 风险收敛）。
func TestBase64RequestSizeLimit(t *testing.T) {
	big := strings.Repeat("QUFB", 3495254) // 解码后 10485762B > 10MiB
	req := &Base64Request{Genre: "pictures", Filename: "a.png", Format: "image/png", Data: big}
	assert.Error(t, req.Validate(), "解码后超 10MB 的 base64 内容应被拒绝")

	small := &Base64Request{Genre: "pictures", Business: "articles", Filename: "a.png", Format: "image/png", Data: "QUFB"}
	assert.NoError(t, small.Validate(), "小内容应放行")
}

// TestBase64ExactLimitAllowed 恰 10MiB 的合法载荷放行：DecodedLen 对
// d%3==1 形态高估 2 字节（padding 预扣）——预判不得误拒边界内载荷
// （上限语义按实际解码字节数）。
func TestBase64ExactLimitAllowed(t *testing.T) {
	payload := bytes.Repeat([]byte{0xFF}, 10<<20) // 恰 10MiB，%3==1 形态
	data := base64.StdEncoding.EncodeToString(payload)

	req := &Base64Request{Genre: "pictures", Business: "articles", Filename: "a.png", Format: "image/png", Data: data}
	assert.NoError(t, req.Validate(), "恰 10MiB（解码后实际字节数）的载荷应放行")

	decoded, err := base64.StdEncoding.DecodeString(data)
	require.NoError(t, err)
	require.Len(t, decoded, 10<<20, "构造自证：解码后恰 10MiB")
}

// SECTION: 分块上传（块编号从 0 起；合并前校验块齐全与总大小）

// chunkFixture 分块用例夹具：锚定 CWD 到仓根、初始化文件名生成器，返回
// 保证唯一的 fileID 与它的临时块目录（与 PrepareChunk 的落盘位置同构）。
func chunkFixture(t *testing.T) (fileID int, tmpDir string) {
	t.Helper()

	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	t.Chdir(root) // storage 根为 CWD 相对路径，锚到仓根统一落盘位

	require.NoError(t, global.InitIDGen(1)) // 文件名 idgen 依赖（纯单测形态自初始化）
	t.Cleanup(global.ResetIDGenForTest)

	fileID = int(time.Now().UnixNano())
	tmpDir, err = storage.Temp().AppendDir("articles").AppendDir("pictures", strconv.Itoa(fileID)).Dir()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = os.RemoveAll(tmpDir)
		removeEmptyParents(filepath.Dir(tmpDir))
	})

	return fileID, tmpDir
}

// removeEmptyParents 自下而上收回块目录的空父目录，遇到非空目录或临时
// 存储根（系统临时目录下的 go-pkg）即止——用例不在系统临时目录留下目录。
func removeEmptyParents(dir string) {
	root := filepath.Join(os.TempDir(), "go-pkg")
	for dir != root {
		if os.Remove(dir) != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// chunkRequest 构造 articles 业务、pictures 类型的分块请求。
func chunkRequest(fileID, total, number int) *ChunkRequest {
	return &ChunkRequest{
		Genre:       "pictures",
		Business:    "articles",
		File:        &multipart.FileHeader{Filename: "a.png"},
		FileId:      fileID,
		ChunksTotal: total,
		ChunkNumber: number,
	}
}

// writeChunk 写出第 n 块（size 字节，内容以块编号填充），模拟单个分块
// 上传落盘。
func writeChunk(t *testing.T, dir string, n, size int) {
	t.Helper()

	require.NoError(t, os.MkdirAll(dir, 0o755))
	chunk := filepath.Join(dir, fmt.Sprintf("chunk-%d", n))
	require.NoError(t, os.WriteFile(chunk, bytes.Repeat([]byte{byte(n)}, size), 0o644))
}

// publicArticlesDir 对外静态目录的 articles 业务段（相对仓根，CWD 已由
// chunkFixture 锚定）。
func publicArticlesDir() string {
	return filepath.Join("storage", "public", "articles")
}

// snapshotFiles 收集 dir 下的全部文件路径；dir 不存在按空集处理（对外目录
// 在用例前可能尚未创建）。
func snapshotFiles(t *testing.T, dir string) map[string]struct{} {
	t.Helper()

	files := make(map[string]struct{})
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if p == dir && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !d.IsDir() {
			files[p] = struct{}{}
		}
		return nil
	})
	require.NoError(t, err)
	return files
}

// publicDiskPath 把接口回填的地址换算成磁盘路径：去掉资源主机与
// /storage/ 前缀后拼到 storage/public 下（public 段不暴露到地址）。
func publicDiskPath(url string) string {
	rel := strings.TrimPrefix(url, global.Config().Server.Resource.Host)
	rel = strings.TrimPrefix(rel, "/storage/")
	return filepath.Join("storage", "public", rel)
}

// mergedChunks 三块各 3 字节按编号顺序拼接后的产物。
var mergedChunks = []byte{0, 0, 0, 1, 1, 1, 2, 2, 2}

// TestFinalizeChunkMergesZeroBasedChunks 多块文件 0 起编号完整流程：前几块
// over=false；末块合并成功、产物大小正确、临时目录删除。
func TestFinalizeChunkMergesZeroBasedChunks(t *testing.T) {
	fileID, tmpDir := chunkFixture(t)
	publicDir := publicArticlesDir()
	before := snapshotFiles(t, publicDir)

	const total = 3

	// 前几块（编号 0 起）：只落盘，不触发合并
	for i := range total - 1 {
		in := chunkRequest(fileID, total, i)
		_, err := new(Service).PrepareChunk(context.Background(), in)
		require.NoError(t, err)
		writeChunk(t, tmpDir, i, 3)

		res, err := new(Service).FinalizeChunk(context.Background(), in)
		require.NoError(t, err)
		require.False(t, res.Over, "非末块不应触发合并")
		require.Empty(t, res.Url, "非末块不应回填文件地址")
	}
	require.Equal(t, before, snapshotFiles(t, publicDir), "非末块不应在对外目录产生文件")

	// 末块（编号 total-1）：触发合并
	in := chunkRequest(fileID, total, total-1)
	_, err := new(Service).PrepareChunk(context.Background(), in)
	require.NoError(t, err)
	writeChunk(t, tmpDir, total-1, 3)

	res, err := new(Service).FinalizeChunk(context.Background(), in)
	require.NoError(t, err)
	require.True(t, res.Over, "末块应触发合并")
	require.NotEmpty(t, res.Url)

	disk := publicDiskPath(res.Url)
	t.Cleanup(func() { _ = os.Remove(disk) })

	body, err := os.ReadFile(disk)
	require.NoError(t, err)
	require.Len(t, body, 9, "合并产物应为三块之和")
	require.Equal(t, mergedChunks, body, "块内容应按编号顺序拼接")
	require.NoDirExists(t, tmpDir, "合并完成后临时块目录应删除")
}

// TestFinalizeChunkSingleBlockFile 单块文件：total=1、number=0 可用（首块
// 即末块）。
func TestFinalizeChunkSingleBlockFile(t *testing.T) {
	fileID, tmpDir := chunkFixture(t)

	in := chunkRequest(fileID, 1, 0)
	_, err := new(Service).PrepareChunk(context.Background(), in)
	require.NoError(t, err)
	writeChunk(t, tmpDir, 0, 5)

	res, err := new(Service).FinalizeChunk(context.Background(), in)
	require.NoError(t, err)
	require.True(t, res.Over)
	require.NotEmpty(t, res.Url)

	disk := publicDiskPath(res.Url)
	t.Cleanup(func() { _ = os.Remove(disk) })

	body, err := os.ReadFile(disk)
	require.NoError(t, err)
	require.Len(t, body, 5)
	require.NoDirExists(t, tmpDir)
}

// TestFinalizeChunkRetriesAfterMissingChunks 缺块：末块先到 → 报「分块未
// 上传完整」且对外目录无新文件；补齐后再发末块 → 成功。
func TestFinalizeChunkRetriesAfterMissingChunks(t *testing.T) {
	fileID, tmpDir := chunkFixture(t)
	publicDir := publicArticlesDir()
	before := snapshotFiles(t, publicDir)

	last := chunkRequest(fileID, 3, 2)
	writeChunk(t, tmpDir, 2, 3)

	_, err := new(Service).FinalizeChunk(context.Background(), last)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "分块未上传完整")
	assert.Equal(t, before, snapshotFiles(t, publicDir), "缺块时不得在对外目录留下文件")

	writeChunk(t, tmpDir, 0, 3)
	writeChunk(t, tmpDir, 1, 3)

	res, err := new(Service).FinalizeChunk(context.Background(), last)
	require.NoError(t, err, "块补齐后重发末块应合并成功")
	require.True(t, res.Over)
	require.NotEmpty(t, res.Url)

	disk := publicDiskPath(res.Url)
	t.Cleanup(func() { _ = os.Remove(disk) })

	body, err := os.ReadFile(disk)
	require.NoError(t, err)
	require.Equal(t, mergedChunks, body, "补齐后合并的产物应完整")
	require.NoDirExists(t, tmpDir)
}

// TestFinalizeChunkRemovesTargetOnMidMergeFailure 合并中途失败（某块读不
// 了内容）→ 已创建的目标文件被删除。
//
// 读不了内容的块用同名目录构造、不用 chmod：目录读得到元数据（过得了
// 合并前校验）、打开成功、读取报「是一个目录」。chmod 约束不了 root，
// 以 root 运行时 chmod 0 的块照样读得出内容，那样的用例只能跳过。
func TestFinalizeChunkRemovesTargetOnMidMergeFailure(t *testing.T) {
	fileID, tmpDir := chunkFixture(t)
	publicDir := publicArticlesDir()
	before := snapshotFiles(t, publicDir)

	for i := range 3 {
		writeChunk(t, tmpDir, i, 3)
	}

	// 把 chunk-1 由文件换成同名目录：合并时打开成功、读取报「是一个目录」
	chunk1 := filepath.Join(tmpDir, "chunk-1")
	require.NoError(t, os.Remove(chunk1))
	require.NoError(t, os.Mkdir(chunk1, 0o755))

	_, err := new(Service).FinalizeChunk(context.Background(), chunkRequest(fileID, 3, 2))
	require.Error(t, err)

	// 失败须发生在写入阶段（块存在但读不了），而非合并前校验——后者不
	// 经过目标文件的创建与删除；钉死底层错误为 EISDIR，确保失败落在块读取阶段
	var xe xerror.XError
	require.ErrorAs(t, err, &xe)
	require.Equal(t, ecode.ErrorFileSave.Code(), xe.ErrorCode(), "应止于写入失败，而非合并前校验拒绝")
	require.ErrorIs(t, err, syscall.EISDIR, "失败应发生在块读取阶段（目录不可读）")
	require.Equal(t, before, snapshotFiles(t, publicDir), "合并中途失败时已创建的目标文件应删除")
}

// TestFinalizeChunkRejectsOversizedResult 合并前预判总大小：超过上限即拒绝，
// 目标文件不落盘。
func TestFinalizeChunkRejectsOversizedResult(t *testing.T) {
	fileID, tmpDir := chunkFixture(t)
	publicDir := publicArticlesDir()
	before := snapshotFiles(t, publicDir)

	orig := maxMergedFileSize
	maxMergedFileSize = 4
	t.Cleanup(func() { maxMergedFileSize = orig })

	for i := range 3 {
		writeChunk(t, tmpDir, i, 3)
	}

	_, err := new(Service).FinalizeChunk(context.Background(), chunkRequest(fileID, 3, 2))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "合并后的文件超出大小上限")
	assert.Equal(t, before, snapshotFiles(t, publicDir), "超限时不得在对外目录留下文件")
}

// TestFinalizeChunkAllowsExactSizeLimit 合并后大小恰等于上限放行（上限语义
// 为「不超过」）。
func TestFinalizeChunkAllowsExactSizeLimit(t *testing.T) {
	fileID, tmpDir := chunkFixture(t)

	orig := maxMergedFileSize
	maxMergedFileSize = 9
	t.Cleanup(func() { maxMergedFileSize = orig })

	for i := range 3 {
		writeChunk(t, tmpDir, i, 3)
	}

	res, err := new(Service).FinalizeChunk(context.Background(), chunkRequest(fileID, 3, 2))
	require.NoError(t, err)
	require.True(t, res.Over)
	require.NotEmpty(t, res.Url)

	disk := publicDiskPath(res.Url)
	t.Cleanup(func() { _ = os.Remove(disk) })

	body, err := os.ReadFile(disk)
	require.NoError(t, err)
	require.Equal(t, mergedChunks, body)
}
