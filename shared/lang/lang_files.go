package lang

import "path/filepath"

// langFilesAt 发现通用词条目录的语言文件（<dir>/*.json）。语言标识取文件
// base 名（与模块 langs 约定一致）；目录不存在时返回空。两个入口：
// langFilesAt("shared/lang/langs") 通用词条（随码权威 msg.go 走）；
// langFilesUnder("modules") 模块词条（文案随模块走）。
func langFilesAt(dir string) []string {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil
	}
	return files
}

// langFilesUnder 发现 base 下各模块的语言文件（<base>/<模块>/langs/*.json）。
// 语言标识取文件 base 名（与 shared/lang/langs 约定一致）；目录不存在时返回空。
func langFilesUnder(base string) []string {
	files, err := filepath.Glob(filepath.Join(base, "*", "langs", "*.json"))
	if err != nil {
		return nil
	}
	return files
}
