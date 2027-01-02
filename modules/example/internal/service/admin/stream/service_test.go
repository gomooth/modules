package stream_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	svc "server-api/modules/example/internal/service/admin/stream"
)

const wantFull = ": connected\n\nid: 1\nevent: tick\ndata: {\"seq\":1}\n\nid: 2\nevent: tick\ndata: {\"seq\":2}\n\nid: 3\nevent: tick\ndata: {\"seq\":3}\n\nevent: end\ndata: {}\n\n"

// TestStreamBytes 写到普通缓冲（非 Flusher）：帧字节逐字相等（守护测试锚：docs/notes.md）。
func TestStreamBytes(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, new(svc.Service).Stream(context.Background(), "", 3, &buf))
	assert.Equal(t, wantFull, buf.String())
}

func TestStreamStartFromCursor(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, new(svc.Service).Stream(context.Background(), "2", 3, &buf))
	assert.Equal(t, ": connected\n\nid: 3\nevent: tick\ndata: {\"seq\":3}\n\nevent: end\ndata: {}\n\n", buf.String())
	for _, after := range []string{"abc", "-5"} {
		buf.Reset()
		require.NoError(t, new(svc.Service).Stream(context.Background(), after, 3, &buf))
		assert.Equal(t, wantFull, buf.String(), after)
	}
}

// cancelWriter 第 N 次写出后取消 ctx：模拟客户端在首帧之后断开。
type cancelWriter struct {
	bytes.Buffer
	cancel   context.CancelFunc
	nth, hit int
}

func (w *cancelWriter) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	w.hit++
	if w.cancel != nil && w.hit >= w.nth {
		w.cancel()
		w.cancel = nil
	}
	return n, err
}

// TestStreamCancelStopsWithoutEnd 首帧后取消：不再推帧、不写 end 帧、返回 nil——
// 客户端断开是流的正常终点（守护测试锚：docs/notes.md）。
func TestStreamCancelStopsWithoutEnd(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	w := &cancelWriter{cancel: cancel, nth: 2}
	require.NoError(t, new(svc.Service).Stream(ctx, "", 3, w))
	assert.Equal(t, ": connected\n\nid: 1\nevent: tick\ndata: {\"seq\":1}\n\n", w.String())
	assert.NotContains(t, w.String(), "event: end")
}
