package logger

type LogConfig struct {
	Dir              string `toml:"dir"`                 // 存储目录路径
	Level            string `toml:"level"`               // 日志级别
	FormatText       string `toml:"format"`              // 日志格式：text-文本(默认)，json-JSON(普遍应用于云服务器)
	StdPrint         bool   `toml:"std_print"`           // 是否打印到控制台
	StdoutOnly       bool   `toml:"stdout_only"`         // 只写控制台、不建文件（容器 + 采集器形态；与 format = "json" 搭配）
	HttpLog          bool   `toml:"http_log"`            // 是否打印 http 日志
	HttpLogOnlyError bool   `toml:"http_log_only_error"` // 是否仅打印 http 错误日志

	// Ship 云端日志直写配置（[app.log.ship]，缺省关；随 app.log 整段不支持
	// 热重载，改动需重启）
	Ship LogShipConfig `toml:"ship"`
}

// LogShipConfig 进程内 OTLP/HTTP 直写云端日志的段配置（[app.log.ship]，
// 段语义详见 docs/configuration.md「日志」）。
type LogShipConfig struct {
	// Enabled 总开关：缺省关、显式开
	Enabled bool `toml:"enabled"`
	// Endpoint 接入点 host[:port]（无前缀取 HTTPS、http:// 前缀走明文）；
	// 带 URL 路径时整串作 URL；空 = 不上报
	Endpoint string `toml:"endpoint"`
	// Level 上报级别（debug/info/warn/error）；空 = 同本地 level
	Level string `toml:"level"`
	// Headers 随请求附带的头：鉴权与目标标识。密钥经变量引用注入
	// （${VAR} / ${VAR:-}，勿用 ${VAR:?}——配置加载期展开整棵树，与开关无关）
	Headers map[string]string `toml:"headers"`
}
