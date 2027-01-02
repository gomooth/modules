package logger

import (
	"log/slog"
	"path"

	pkglogger "github.com/gomooth/framework/logger"
)

const defaultLogPath = "storage/logs"

func New(cnf LogConfig, category string) *slog.Logger {
	var base *slog.Logger
	if cnf.StdoutOnly {
		// 只写控制台、不建目录不落文件（容器 + 采集器形态；与 format = "json" 搭配）
		base = pkglogger.NewConsoleLogger(
			pkglogger.WithLevelString(cnf.Level),
			pkglogger.WithFormatString(cnf.FormatText), // 非 "json"（含空串）一律 text
		)
	} else {
		logPath := defaultLogPath
		if len(cnf.Dir) > 0 {
			logPath = cnf.Dir
		}
		logPath = path.Join(logPath, category)

		base = pkglogger.NewFileLogger(
			logPath,
			pkglogger.WithLevelString(cnf.Level),
			pkglogger.WithFormatString(cnf.FormatText), // 非 "json"（含空串）一律 text
			pkglogger.WithStdPrint(cnf.StdPrint),
		)
	}

	// 留住扇出之前的本地形态：只落本地、不入远端的调用方（otel 导出失败的错误行）经 LocalOnly() 取用
	setLocalOnly(base)

	// Ship 开启时包远端扇出（双写本地文件与晚挂载的远端槽，见 fanout.go）
	if cnf.Ship.Enabled {
		return slog.New(newFanoutHandler(base.Handler()))
	}
	return base
}
