// account_gen.go 自动建号的账号/昵称/头像生成规则：账号清洗恒合法
//（≤24 基名 + 可选 _+6 位随机后缀，总长恒 ≤31 < 列宽 32）、查重含软删行
//（users.account 全表唯一索引不豁免软删）；昵称按 rune 截断、头像仅收 http(s)
// 且长度合规——防止 IdP claims 写爆列宽。

package oidc

import (
	"context"
	"crypto/rand"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/gomooth/xerror"

	"server-api/modules/account/internal/dao"
	"server-api/shared/ecode"
)

// 账号生成的长度与重试上限（列宽 users.account = 32）。
const (
	accountBaseMaxLen = 24     // 清洗后基名上限（留给后缀空间）
	accountSuffixLen  = 6      // 撞名后缀长度（_ + 6 位，总长 ≤31）
	accountMaxRetry   = 8      // 撞名随机重试上限
	accountFallback   = "oidc" // 候选全部清洗为空的兜底
)

// nicknameMaxLen/avatarURLMaxLen 对应 users 列宽（昵称 32、头像 128）。
const (
	nicknameMaxLen  = 32
	avatarURLMaxLen = 128
)

// randomSuffixCharset 撞名后缀字符集（小写字母 + 数字）。
const randomSuffixCharset = "abcdefghijklmnopqrstuvwxyz0123456789"

// generateUniqueAccount 生成合法且唯一的 users.Account：
//   - 候选顺序：claimVal（account_claim 对应值，email 由调用方取 @ 前局部）
//     → fallbackUsername → fallbackEmail 局部 → "oidc_" + sub；
//   - 清洗：转小写、仅保留 [a-z0-9._-]、去首尾标点、截断 ≤24，全空兜底 "oidc"；
//   - 唯一性：AccountExistsUnscoped 查重（含软删行——users.account 全表唯一
//     索引不豁免软删），占用则追加 "_" + 6 位密码学随机小写字母数字重试，
//     最多 8 次；基名 ≤24 恒有后缀空间，总长恒 ≤31。
//
// 查重失败原样上抛（DAO 已包业务码）；重试耗尽折 ecode.ErrorSavedData
// （500 族数据层失败——8×36^6 空间耗尽属环境级异常，非调用方可修复）。
func generateUniqueAccount(ctx context.Context, claimVal, fallbackUsername, fallbackEmail, sub string) (string, error) {
	candidates := []string{
		claimVal,
		fallbackUsername,
		emailLocalPart(fallbackEmail),
		"oidc_" + sub,
	}

	base := accountFallback
	for _, candidate := range candidates {
		if cleaned := sanitizeAccount(candidate); cleaned != "" {
			base = cleaned
			break
		}
	}
	base = truncateRunes(base, accountBaseMaxLen)

	for attempt := 0; ; attempt++ {
		exists, err := dao.NewUser().AccountExistsUnscoped(ctx, base)
		if err != nil {
			return "", err
		}
		if !exists {
			return base, nil
		}
		if attempt >= accountMaxRetry {
			slog.ErrorContext(ctx, "oidc: 自动生成账号重试耗尽", "base", base)
			return "", xerror.NewXCode(ecode.ErrorSavedData, "自动生成账号失败，请稍后重试")
		}
		base = truncateRunes(base, accountBaseMaxLen) + "_" + randomSuffix(accountSuffixLen)
	}
}

// sanitizeAccount 账号清洗：转小写 → 剔除 [a-z0-9._-] 以外字符 → 去首尾标点。
func sanitizeAccount(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range strings.ToLower(raw) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	return strings.Trim(b.String(), "._-")
}

// emailLocalPart email 的 @ 前局部（无 @ 或空返回空串——交回候选链回落）。
func emailLocalPart(email string) string {
	local, _, ok := strings.Cut(strings.ToLower(strings.TrimSpace(email)), "@")
	if !ok || local == "" {
		return ""
	}
	return local
}

// randomSuffix n 位密码学随机小写字母数字（crypto/rand Read 恒成功）。
func randomSuffix(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = randomSuffixCharset[int(b[i])%len(randomSuffixCharset)]
	}
	return string(b)
}

func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max])
}

// safeAvatarURL 头像地址安全口径：仅收 http:// 或 https:// 前缀且长度 ≤128
// （users.avatar_url 列宽），超限/异型一律留空串，防 IdP claims 写爆列宽。
func safeAvatarURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return ""
	}
	if utf8.RuneCountInString(raw) > avatarURLMaxLen {
		return ""
	}
	return raw
}
