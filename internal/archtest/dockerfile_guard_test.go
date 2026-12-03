// Dockerfile 语法守护：RUN 指令由 /bin/sh 原样执行，`$$` 是 shell PID
// 而非 Makefile 转义语境的字面 `$`——`$$(...)` 形态在 sh 里是语法错误
// （或语义错位），历史上曾使 docker build 整体不可用而 CI 只跑 go build
// 无从发现（版本注入转义事故，2026-12 修复）。本守护钉住 Dockerfile 零
// `$$`（含 `$$VAR` 形态）：源文本对拍（不构建镜像，轻量常驻）。
package archtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

func TestDockerfileNoMakefileEscapeDollarDollar(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(root, "Dockerfile"))
	require.NoError(t, err)

	if i := strings.Index(string(raw), "$$"); i >= 0 {
		line := strings.Count(string(raw)[:i], "\n") + 1
		t.Fatalf("Dockerfile 第 %d 行出现 $$ ——RUN 由 /bin/sh 执行，$$ 是 shell PID 而非转义字面 $（Makefile 语境专属），须改写为单 $", line)
	}
}
