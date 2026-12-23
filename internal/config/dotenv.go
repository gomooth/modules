package config

import (
	"bufio"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/gomooth/xerror"
)

// dotenvNamePattern .env 变量名合法形态：字母或下划线开头，其余为字母、数字、下划线
var dotenvNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ParseDotenv 逐行解析 .env 内容（与 docker compose 的 .env 格式兼容），
// 返回变量表；同名变量后者覆盖前者。
//
// 行规则：首行剥 UTF-8 BOM，再剥行尾 \r、去首尾空白；空行与 # 开头的注释
// 行跳过；export 前缀剥离；首个 = 左侧为变量名（非法形态报错），右侧为值。
// 值的三种形态：单引号包裹取字面（不处理转义）；双引号包裹去引号并处理
// \\、\"、\n、\t 四种转义（strconv.Unquote 要求 Go 转义全集，故手写扫描）；
// 闭合引号之后的内容（行内注释、尾随空白）一律忽略；无引号取到第一个
// 「空格+#」（行内注释）之前再去尾空白。引号未闭合按无引号处理。
func ParseDotenv(r io.Reader) (map[string]string, error) {
	vars := make(map[string]string)
	scanner := bufio.NewScanner(r)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if lineNo == 1 {
			line = strings.TrimPrefix(line, "\xEF\xBB\xBF")
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))

		eq := strings.Index(line, "=")
		if eq < 0 {
			return nil, xerror.Errorf("第 %d 行：缺少 =", lineNo)
		}
		name := strings.TrimSpace(line[:eq])
		if !dotenvNamePattern.MatchString(name) {
			return nil, xerror.Errorf("第 %d 行：非法变量名 %q", lineNo, name)
		}
		vars[name] = parseDotenvValue(strings.TrimSpace(line[eq+1:]))
	}
	if err := scanner.Err(); err != nil {
		return nil, xerror.Wrap(err, "读取 .env 内容失败")
	}
	return vars, nil
}

// parseDotenvValue 解析 = 右侧的值（已去首尾空白）：值以引号开头时先找
// 与开头配对的闭合引号——找到则取引号内内容（单引号字面、双引号处理转
// 义），闭合引号之后的行内注释与尾随空白一律忽略；找不到闭合引号按无引
// 号处理。无引号截掉行内注释（第一个「空格+#」起）后去尾空白。
func parseDotenvValue(raw string) string {
	if len(raw) > 0 && (raw[0] == '\'' || raw[0] == '"') {
		if end := closingDotenvQuoteIndex(raw, raw[0]); end >= 0 {
			if raw[0] == '\'' {
				return raw[1:end]
			}
			return unescapeDotenvDoubleQuoted(raw[1:end])
		}
	}
	if idx := strings.Index(raw, " #"); idx >= 0 {
		raw = raw[:idx]
	}
	return strings.TrimRight(raw, " \t")
}

// closingDotenvQuoteIndex 返回与 s 开头同种引号配对的闭合引号下标，找不
// 到返回 -1。双引号内尊重转义扫描：反斜杠连同其后字符成对跳过（与
// unescapeDotenvDoubleQuoted 的消费粒度一致），故 \" 不算闭合；单引号无
// 转义，取首个同种引号。
func closingDotenvQuoteIndex(s string, quote byte) int {
	for i := 1; i < len(s); i++ {
		if quote == '"' && s[i] == '\\' {
			i++
			continue
		}
		if s[i] == quote {
			return i
		}
	}
	return -1
}

// unescapeDotenvDoubleQuoted 处理双引号值内的转义：\\ → \、\" → "、
// \n → 换行、\t → 制表符；其余反斜杠序列按字面保留。
func unescapeDotenvDoubleQuoted(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		switch s[i+1] {
		case '\\':
			b.WriteByte('\\')
		case '"':
			b.WriteByte('"')
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i+1])
		}
		i++
	}
	return b.String()
}

// LoadDotenv 从文件读取并解析 .env；文件不存在返回 nil, nil（不视为错误，
// 供调用方按「未提供」处理）。
func LoadDotenv(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, xerror.Wrap(err, "打开 .env 文件失败")
	}
	defer func() { _ = f.Close() }()
	return ParseDotenv(f)
}
