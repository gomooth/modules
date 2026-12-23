package database

import "strings"

// LikeEscapeClause LIKE 子句的转义声明，与 EscapeLike 配对使用（转义符 '!'）：
// 调用方写 "col LIKE ? " + database.LikeEscapeClause，参数经 EscapeLike 转义后再拼 %。
// 选 '!' 而非 '\'：MySQL 缺省模式下字符串字面量内反斜杠是转义符，ESCAPE '\' 不可写。
const LikeEscapeClause = "ESCAPE '!'"

// EscapeLike 转义 LIKE 通配符（%、_）与转义符自身（!）：关键字按字面匹配，
// 用户输入的 % 与 _ 不变成通配（不转义即全表通配，account=% 就是全表）。
// 替换序先转义符自身（!→!!），再 %→!%、_→!_——漏转义符自身则 !% 得 !!%、
// 序错则 !!!!%，均非 !!!%。
func EscapeLike(s string) string {
	s = strings.ReplaceAll(s, "!", "!!")
	s = strings.ReplaceAll(s, "%", "!%")
	s = strings.ReplaceAll(s, "_", "!_")
	return s
}
