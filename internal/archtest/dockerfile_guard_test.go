// Dockerfile 源文本守护（不构建镜像，轻量常驻）：
//   - 零 `$$`：RUN 指令由 /bin/sh 原样执行，`$$` 是 shell PID 而非 Makefile
//     转义语境的字面 `$`——`$$(...)` 形态在 sh 里是语法错误（或语义错位），
//     历史上曾使 docker build 整体不可用而 CI 只跑 go build 无从发现
//     （版本注入转义事故，2026-12 修复）。
//   - 构建阶段安装 git：版本注入靠 git 取值，缺失时镜像内版本无声回落。
package archtest

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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

// dockerfilePart Dockerfile 的一个物理行：no 为行号（从 1 计），text 为去首尾
// 空白后的原文（续行符保留）。
type dockerfilePart struct {
	no   int
	text string
}

// dockerfileLine Dockerfile 的一条指令：行尾反斜杠的续行归入同一条，注释行
// 剔除。parts 依次为各物理行；text 为去掉续行符后以空格并回的整条指令文本。
type dockerfileLine struct {
	parts []dockerfilePart
	text  string
}

// lineOf needle 所在物理行的行号（needle 须完整落在同一物理行内）；不含
// needle 返回 0。
func (l dockerfileLine) lineOf(needle string) int {
	for _, part := range l.parts {
		if strings.Contains(part.text, needle) {
			return part.no
		}
	}
	return 0
}

// isDockerfileFrom 行是否为 FROM 指令（大小写不敏感；注释行不算）。
func isDockerfileFrom(line string) bool {
	fields := strings.Fields(line)
	return len(fields) > 0 && strings.EqualFold(fields[0], "FROM")
}

// dockerfileFromAlias FROM 指令的阶段别名（`FROM <image> AS <alias>`，大小写
// 不敏感）；无别名或不是 FROM 指令时返回空串。
func dockerfileFromAlias(line string) string {
	fields := strings.Fields(line)
	if len(fields) >= 4 && isDockerfileFrom(line) && strings.EqualFold(fields[2], "AS") {
		return fields[3]
	}
	return ""
}

// isDockerfileComment 空行或 `#` 起首的注释行。
func isDockerfileComment(line string) bool {
	return line == "" || strings.HasPrefix(line, "#")
}

// dockerfileStageLines 取别名为 alias 的阶段（其 FROM 到下一条 FROM 之间）的
// 指令。阶段按别名定位而非位置（运行阶段可能排在构建阶段之前）。续行指令
// 中间的注释行剔除——只在注释里出现的词不参与后续判定。
func dockerfileStageLines(content, alias string) ([]dockerfileLine, bool) {
	rawLines := strings.Split(content, "\n")

	start := -1
	for i, line := range rawLines {
		if dockerfileFromAlias(line) == alias {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, false
	}
	end := len(rawLines)
	for i := start + 1; i < len(rawLines); i++ {
		if isDockerfileFrom(rawLines[i]) {
			end = i
			break
		}
	}

	var stage []dockerfileLine
	for i := start + 1; i < end; {
		var line dockerfileLine
		for continued := true; continued && i < end; {
			part := dockerfilePart{no: i + 1, text: strings.TrimSpace(rawLines[i])}
			i++
			if isDockerfileComment(part.text) {
				continue
			}
			line.parts = append(line.parts, part)
			continued = strings.HasSuffix(part.text, "\\")
		}
		if len(line.parts) == 0 {
			continue
		}
		texts := make([]string, 0, len(line.parts))
		for _, part := range line.parts {
			texts = append(texts, strings.TrimSuffix(part.text, "\\"))
		}
		line.text = strings.Join(texts, " ")
		stage = append(stage, line)
	}
	return stage, true
}

// apkAddPackages apk add 指令安装的包名：取 `apk add` 之后的词，止于同一条
// 指令里的下一个 shell 命令（`&& git --version` 不算安装 git）。非 apk add
// 指令返回 nil。
func apkAddPackages(instruction string) []string {
	i := strings.Index(instruction, "apk add")
	if i < 0 {
		return nil
	}
	var pkgs []string
	for _, field := range strings.Fields(instruction[i+len("apk add"):]) {
		if strings.ContainsAny(field, ";&|") {
			break
		}
		pkgs = append(pkgs, field)
	}
	return pkgs
}

// TestDockerfileStageLinesParses 阶段解析与包名提取的纯函数自测：按别名
// 定位阶段、续行并回、注释剔除（只在注释里出现的 git 不算安装）、行号指向
// 所在物理行、包名止于同指令的下一个命令。
func TestDockerfileStageLinesParses(t *testing.T) {
	const fixture = `
FROM alpine:3.24 AS runtime
RUN apk add tzdata

FROM golang:1.27-alpine AS builder
RUN set -eux \
    # git 供版本注入取值，基础镜像不带
    && apk add upx make \
    gcc musl-dev git \
    && upx --version
RUN apk add make && git --version

FROM scratch
`

	stage, found := dockerfileStageLines(fixture, "builder")
	require.True(t, found, "应按别名定位到构建阶段")
	require.Len(t, stage, 2, "注释行不计、续行并回后应为两条指令")
	assert.Equal(t, 8, stage[0].lineOf("apk add"), "行号指向 apk add 所在物理行（从 1 计），不是指令首行")
	assert.Equal(t, []string{"upx", "make", "gcc", "musl-dev", "git"}, apkAddPackages(stage[0].text), "续行里的包名应并回同一条指令")
	assert.Equal(t, 11, stage[1].lineOf("apk add"))
	assert.Equal(t, []string{"make"}, apkAddPackages(stage[1].text), "包名止于同指令的下一个命令：git --version 不算安装")

	runtime, found := dockerfileStageLines(fixture, "runtime")
	require.True(t, found)
	require.Len(t, runtime, 1, "阶段的指令到下一条 FROM 为止")
	assert.Equal(t, []string{"tzdata"}, apkAddPackages(runtime[0].text))

	_, found = dockerfileStageLines(fixture, "missing")
	assert.False(t, found, "不存在的别名阶段应报告未找到")
	assert.Nil(t, apkAddPackages("RUN go build ./..."), "非 apk add 指令")
}

// TestDockerfileBuilderStageInstallsGit 构建阶段的 apk add 须安装 git：版本注入
// 经 `git describe` / `git rev-parse` 取值，基础镜像不带 git——从 apk add 里
// 去掉 git 后两项取值失败回落到缺省（版本 dev、提交 unknown），构建不报错、
// 仓内测试照常全绿，只有镜像内 `-version` 的输出能发现。源文本对拍，不构建
// 镜像。
func TestDockerfileBuilderStageInstallsGit(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(root, "Dockerfile"))
	require.NoError(t, err)

	stage, found := dockerfileStageLines(string(raw), "builder")
	require.True(t, found, "Dockerfile 未找到别名为 builder 的构建阶段（FROM … AS builder）")

	var adds []int
	installed := false
	for _, line := range stage {
		no := line.lineOf("apk add")
		if no == 0 {
			continue
		}
		adds = append(adds, no)
		if slices.Contains(apkAddPackages(line.text), "git") {
			installed = true
		}
	}
	require.NotEmpty(t, adds, "Dockerfile 构建阶段没有 apk add 指令")
	nums := make([]string, 0, len(adds))
	for _, no := range adds {
		nums = append(nums, strconv.Itoa(no))
	}
	require.True(t, installed,
		"Dockerfile 第 %s 行的 apk add 未安装 git——版本注入靠 git 取值，缺了它镜像内版本号与提交哈希会无声回落为 dev / unknown", strings.Join(nums, "、"))
}

// TestDockerfileBuilderTrimsPath 构建阶段的 go build 须带 -trimpath，与 make build 对齐
// （镜像内 panic 栈同为模块相对路径）
func TestDockerfileBuilderTrimsPath(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(root, "Dockerfile"))
	require.NoError(t, err)
	stage, found := dockerfileStageLines(string(raw), "builder")
	require.True(t, found)
	var builds []string
	for _, line := range stage {
		if strings.Contains(line.text, "go build ") {
			builds = append(builds, line.text)
		}
	}
	require.Len(t, builds, 1, "构建阶段恰一条 go build")
	assert.Contains(t, builds[0], " -trimpath ", "go build 须带 -trimpath")
}
