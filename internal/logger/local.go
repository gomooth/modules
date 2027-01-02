package logger

import (
	"log/slog"
	"sync/atomic"
)

// localBox 包一层再存 atomic.Value：直接存 nil 接口会 panic。
type localBox struct{ l *slog.Logger }

// localOnly 最近一次 New 装配出的本地形态日志器——扇出之前的 base（文件或控制台
// 日志器）。供「只落本地、不入远端扇出」的调用方使用：otel 导出失败的错误行若
// 经缺省日志器（ship 开启时带扇出）输出，会被再次送进同一导出管道——连接级故障
// 下每轮导出一条、自激并挤占有界队列，把故障期间的真实记录挤掉。
var localOnly atomic.Value

func setLocalOnly(l *slog.Logger) { localOnly.Store(localBox{l}) }

// LocalOnly 返回只写本地、不经远端扇出的日志器（ship 未开启时即缺省日志器本身）；
// 未经 New 装配时回落 slog.Default()。
func LocalOnly() *slog.Logger {
	if b, ok := localOnly.Load().(localBox); ok && b.l != nil {
		return b.l
	}
	return slog.Default()
}

// ResetLocalOnlyForTest 清空本地形态日志器（仅测试用：让 LocalOnly 回落到
// slog.Default()，便于用捕获缓冲断言）。
func ResetLocalOnlyForTest() { localOnly.Store(localBox{}) }
