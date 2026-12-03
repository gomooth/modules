package global

import (
	"log/slog"

	"server-api/internal/config"
	"server-api/internal/logger"
)

var Log *slog.Logger

func InitLogger(category string) error {
	Log = logger.New(config.Current().App.Log, category)
	slog.SetDefault(Log)
	return nil
}
