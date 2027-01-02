// otel SDK 导入边界守护：otel 的 SDK（`go.opentelemetry.io/otel/sdk/**`）与
// exporter（`go.opentelemetry.io/otel/exporters/**`）只准 `internal/telemetry`
// 引——provider 装配是平台级机制，业务与平台其他包至多引 API 层
// （`go.opentelemetry.io/otel`、`otel/trace`、`otel/log`、`otel/metric`），
// 拿不到 SDK 类型就装配不出第二套 provider。判定基于 go/parser 的 import 表
// 而非文本 contains（注释提及路径不算引入）；_test.go 不参与（测试引
// sdk/trace/tracetest 等测试夹具属测试面自由）。
package archtest

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// checkOTelSDKImportBoundary 扫描 root 下非测试 Go 源码的 import（go/parser）：
// 路径以 go.opentelemetry.io/otel/sdk 或 go.opentelemetry.io/otel/exporters 开头、
// 且文件不在 internal/telemetry/ 下即违规；跳过点目录、storage、vendor。
func checkOTelSDKImportBoundary(root string) []string {
	var violations []string
	telemetryPrefix := "internal" + string(filepath.Separator) + "telemetry" + string(filepath.Separator)
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "storage" || d.Name() == "vendor") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		if strings.HasPrefix(rel, telemetryPrefix) {
			return nil // internal/telemetry 是 SDK/exporter 唯一合法消费位
		}
		fset := token.NewFileSet()
		astFile, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if parseErr != nil {
			violations = append(violations, fmt.Sprintf("解析 %s 失败: %v", rel, parseErr))
			return nil
		}
		for _, imp := range astFile.Imports {
			importPath := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(importPath, "go.opentelemetry.io/otel/sdk") ||
				strings.HasPrefix(importPath, "go.opentelemetry.io/otel/exporters") {
				violations = append(violations, fmt.Sprintf(
					"%s 引用了 otel SDK/exporter（SDK 装配只准 internal/telemetry）: %s", rel, importPath))
			}
		}
		return nil
	})
	if walkErr != nil {
		violations = append(violations, fmt.Sprintf("扫描仓库失败: %v", walkErr))
	}
	return violations
}

// TestOTelSDKOnlyInTelemetry 真实仓树：otel SDK/exporter 的 import 只出现在
// internal/telemetry（零违规）。
func TestOTelSDKOnlyInTelemetry(t *testing.T) {
	if vs := checkOTelSDKImportBoundary(projectRoot(t)); len(vs) > 0 {
		for _, v := range vs {
			t.Error(v)
		}
	}
}

func TestCheckOTelSDKImportBoundarySynthetic(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  int
	}{
		{
			name: "telemetry 内引 sdk/log 合法（唯一豁免子树）",
			files: map[string]string{
				"internal/telemetry/logpipeline.go": "package telemetry\n\nimport \"go.opentelemetry.io/otel/sdk/log\"\n\nvar _ = log.SchemaURL\n",
			},
			want: 0,
		},
		{
			name: "平台其他包引 sdk/log 违规",
			files: map[string]string{
				"internal/logger/logger.go": "package logger\n\nimport \"go.opentelemetry.io/otel/sdk/log\"\n\nvar _ = log.SchemaURL\n",
			},
			want: 1,
		},
		{
			name: "注释提及 SDK 路径不算引入（按 import 表判定，非文本扫描）",
			files: map[string]string{
				"internal/logger/logger.go": "package logger\n\n// 用法参考 go.opentelemetry.io/otel/sdk/log（仅文档提及，未引入）\nfunc Log() {}\n",
			},
			want: 0,
		},
		{
			name: "测试文件引 exporter 豁免（_test.go 不参与判定）",
			files: map[string]string{
				"internal/logger/logger_test.go": "package logger\n\nimport \"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp\"\n\nvar _ = otlploghttp.New\n",
			},
			want: 0,
		},
		{
			name: "API 层 import 不违规（otel/trace 与裸 otel 任意位置可引）",
			files: map[string]string{
				"modules/example/internal/service/user/service.go": "package user\n\nimport \"go.opentelemetry.io/otel/trace\"\n\nvar _ trace.Tracer\n",
				"internal/httpserver/trace_context.go":             "package httpserver\n\nimport \"go.opentelemetry.io/otel\"\n\nvar _ = otel.GetTracerProvider\n",
			},
			want: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeSyntheticTree(t, root, tc.files)
			if vs := checkOTelSDKImportBoundary(root); len(vs) != tc.want {
				t.Fatalf("违规数 = %d, want = %d：%v", len(vs), tc.want, vs)
			}
		})
	}
}
