package file

import (
	"mime/multipart"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestChunkRequestValidateAcceptsZeroBasedRange 块编号从 0 起：首块编号 0
// 是合法入参（校验曾拒绝 0 号块，而合并恰从 chunk-0 读起——分块通道无法
// 完成一次上传）。
func TestChunkRequestValidateAcceptsZeroBasedRange(t *testing.T) {
	in := &ChunkRequest{Genre: "pictures", Business: "articles", File: &multipart.FileHeader{Filename: "a.png"}, FileId: 7, ChunksTotal: 3, ChunkNumber: 0}
	require.NoError(t, in.Validate())
}

// TestChunkRequestValidateRejectsOutOfRange 分块范围校验：块编号须落在
// [0, ChunksTotal) 内，总块数须落在 [1, maxChunkCount] 内。
func TestChunkRequestValidateRejectsOutOfRange(t *testing.T) {
	cases := []struct {
		name        string
		chunksTotal int
		chunkNumber int
	}{
		{"块编号等于总块数", 3, 3},
		{"块编号为负", 3, -1},
		{"总块数为零", 0, 0},
		{"总块数超过上限", 101, 1},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := &ChunkRequest{Genre: "pictures", Business: "articles", File: &multipart.FileHeader{Filename: "a.png"}, FileId: 7, ChunksTotal: c.chunksTotal, ChunkNumber: c.chunkNumber}
			err := in.Validate()
			require.Error(t, err)
			require.Contains(t, err.Error(), "分块参数错误")
		})
	}
}

// TestChunkRequestValidateRejectsUnknownTypeAndExtension 分块上传与简单上传
// 共用类型与扩展名白名单（分块通道曾无白名单：任意类型、任意扩展名都能经
// 合并落进对外静态目录）。
func TestChunkRequestValidateRejectsUnknownTypeAndExtension(t *testing.T) {
	cases := []struct {
		name     string
		genre    string
		filename string
		wantMsg  string
	}{
		{"未知类型", "evil", "poc.bin", "不支持的上传类型"},
		{"图片类型下的网页扩展名", "pictures", "poc.html", "图片格式不对"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := &ChunkRequest{Genre: c.genre, Business: "articles", File: &multipart.FileHeader{Filename: c.filename}, FileId: 7, ChunksTotal: 3, ChunkNumber: 1}
			err := in.Validate()
			require.Error(t, err)
			require.Contains(t, err.Error(), c.wantMsg)
		})
	}
}

// TestChunkRequestValidateAcceptsUpperBounds 范围上界按「含端点」放行：
// 总块数恰为上限、块编号恰为末块均合法。
func TestChunkRequestValidateAcceptsUpperBounds(t *testing.T) {
	cases := []struct {
		name        string
		chunksTotal int
		chunkNumber int
	}{
		{"总块数恰为上限的首块", 100, 0},
		{"总块数恰为上限的末块", 100, 99},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := &ChunkRequest{Genre: "pictures", Business: "articles", File: &multipart.FileHeader{Filename: "a.png"}, FileId: 7, ChunksTotal: c.chunksTotal, ChunkNumber: c.chunkNumber}
			require.NoError(t, in.Validate())
		})
	}
}

// TestUploadRequestValidateSharesWhitelist 提取出的类型与扩展名白名单：
// 白名单内放行，不在白名单的扩展名报错。
func TestUploadRequestValidateSharesWhitelist(t *testing.T) {
	require.NoError(t, validateUploadType("attachments", "a.pdf"))
	require.Error(t, validateUploadType("attachments", "a.exe"))
	require.NoError(t, validateUploadType("videos", "a.mp4"))
}

// TestUploadRequestValidateEnforcesWhitelist 简单上传经共用白名单拒绝非法
// 类型与扩展名（白名单提取前后行为不变）。
func TestUploadRequestValidateEnforcesWhitelist(t *testing.T) {
	require.NoError(t, (&UploadRequest{Genre: "pictures", Business: "articles", File: &multipart.FileHeader{Filename: "a.png"}}).Validate())

	err := (&UploadRequest{Genre: "pictures", Business: "articles", File: &multipart.FileHeader{Filename: "a.exe"}}).Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "图片格式不对")

	err = (&UploadRequest{Genre: "evil", Business: "articles", File: &multipart.FileHeader{Filename: "a.png"}}).Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "不支持的上传类型")
}

// TestUploadRequestsRejectUnknownBusiness 三个上传通道在请求层校验 business
// 白名单，放行允许值、拒绝空值与未知取值。
func TestUploadRequestsRejectUnknownBusiness(t *testing.T) {
	okFile := &multipart.FileHeader{Filename: "a.png"}

	for _, business := range []string{"articles", "icons", "banners"} {
		require.NoError(t, (&UploadRequest{Genre: "pictures", Business: business, File: okFile}).Validate(), "简单上传 business=%q", business)
		require.NoError(t, (&Base64Request{Genre: "pictures", Business: business, Filename: "a.png", Format: "image/png", Data: "QUFB"}).Validate(), "base64 上传 business=%q", business)
		require.NoError(t, (&ChunkRequest{Genre: "pictures", Business: business, File: okFile, FileId: 7, ChunksTotal: 3, ChunkNumber: 0}).Validate(), "分块上传 business=%q", business)
	}

	for _, business := range []string{"", "evil", "Articles"} {
		err := (&UploadRequest{Genre: "pictures", Business: business, File: okFile}).Validate()
		require.Error(t, err, "简单上传 business=%q 应拒绝", business)
		assert.Contains(t, err.Error(), "不支持的上传业务")

		err = (&Base64Request{Genre: "pictures", Business: business, Filename: "a.png", Format: "image/png", Data: "QUFB"}).Validate()
		require.Error(t, err, "base64 上传 business=%q 应拒绝", business)
		assert.Contains(t, err.Error(), "不支持的上传业务", "base64 上传 business=%q", business)

		err = (&ChunkRequest{Genre: "pictures", Business: business, File: okFile, FileId: 7, ChunksTotal: 3, ChunkNumber: 0}).Validate()
		require.Error(t, err, "分块上传 business=%q 应拒绝", business)
		assert.Contains(t, err.Error(), "不支持的上传业务", "分块上传 business=%q", business)
	}
}
