package global

import (
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"server-api/internal/config"
)

// TestInitLoggerNoSecretLeak 启动期配置日志泄密守护：debug 级别下
// InitLogger 的输出不得携带配置敏感值（app.secret 等——曾经的全量
// config dump 会带出 JWT 密钥/管理员密码/DSN）。
func TestInitLoggerNoSecretLeak(t *testing.T) {
	dir := t.TempDir()

	oldApp := config.Current().App
	oldDefault := slog.Default()
	prevLog := Log
	t.Cleanup(func() {
		config.Current().App = oldApp
		slog.SetDefault(oldDefault)
		Log = prevLog
	})

	const fakeSecret = "leak-canary-secret-9f3a1c"
	config.Current().App.Secret = fakeSecret
	config.Current().App.Log.Dir = dir
	config.Current().App.Log.Level = "debug"
	config.Current().App.Log.StdPrint = false

	require.NoError(t, InitLogger("secret-leak-test"))
	// 探针行：保证 debug 通道有输出载体（守护对象是 InitLogger 换装后的
	// default 通道整体，非仅 InitLogger 自身输出）
	slog.Debug("secret leak probe line")

	// 收集该 category 目录下全部日志文件内容
	var body strings.Builder
	require.NoError(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		body.Write(b)
		return nil
	}))
	require.NotEmpty(t, body.String(), "debug 级别应产出日志内容（测试前置）")

	require.NotContains(t, body.String(), fakeSecret,
		"启动期日志不得携带 app.secret（配置敏感值泄密）")
}
