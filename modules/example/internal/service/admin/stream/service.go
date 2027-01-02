// Package stream 事件流演示域的能力包：把演示流写到 io.Writer（与 gin 解耦，
// 单测用 bytes.Buffer 即可）。
package stream

import (
	"context"
	"io"
	"strconv"
	"strings"

	"github.com/gomooth/pkg/http/sse"
)

// Service 演示流服务。
type Service struct{}

// Stream 推送演示事件流：先写一行注释预热，再从游标之后按序推 tick 帧
// （id 带序号、data {"seq":n}）直到 count，最后写 end 帧收口。after 为
// Last-Event-ID / query 续传游标（非法或非正数归 0）。ctx 结束或写失败即安静
// 收口返回 nil——客户端断开是流的正常终点，不上抛。
func (s *Service) Stream(ctx context.Context, after string, count int, w io.Writer) error {
	start := 0
	if n, err := strconv.Atoi(strings.TrimSpace(after)); err == nil && n > 0 {
		start = n
	}
	if err := sse.WriteComment(w, "connected"); err != nil {
		return nil // 写不出预热注释 = 连接已不可用
	}
	for seq := start + 1; seq <= count; seq++ {
		if ctx.Err() != nil {
			return nil
		}
		payload := []byte(`{"seq":` + strconv.Itoa(seq) + `}`)
		if err := sse.WriteEventID(w, strconv.Itoa(seq), "tick", payload); err != nil {
			return nil
		}
	}
	_ = sse.WriteEvent(w, "end", []byte("{}"))
	return nil
}
