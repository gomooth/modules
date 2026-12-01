// Package core rbac 模块核心能力（词汇表/权限集/匹配器——业务包，
// 面与 service 消费；不含面依赖）。
package core

import (
	"strings"

	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/model"
)

// MatchPermission 权限点匹配（纯函数，校验件与 facade 共用）：
//   - 精确命中：method 全等 + path 全等
//   - 前缀授权：权限点 path 尾缀 "/*"——请求 path 以其前缀开头（按段边界，
//     "/users/*" 不匹配 "/usersx/1"）
//   - 参数段通配：权限点段 ":x" 匹配请求 path 对应段的任意非空值（单段，
//     不吞多段）
//   - method 严格区分；仅启用状态的 API 点参与匹配
func MatchPermission(perms []model.Permission, method, path string) bool {
	for _, p := range perms {
		if p.Type != attr.PermissionTypeAPI || p.State != 1 {
			continue
		}
		if p.Method != method {
			continue
		}
		if pathMatches(p.Path, path) {
			return true
		}
	}
	return false
}

// pathMatches 权限点 path（注册形态）与请求 path 的段级匹配：
//   - 权限点带 "/*" 尾缀 → 前缀授权：请求段数 ≥ 权限点段数（剥离尾缀后）
//     且逐段匹配
//   - 不带尾缀 → 精确授权：段数相等且逐段匹配
func pathMatches(permPath, reqPath string) bool {
	prefixGrant := strings.HasSuffix(permPath, "/*")
	if prefixGrant {
		permPath = strings.TrimSuffix(permPath, "/*")
	}

	permSegs := splitSegments(permPath)
	reqSegs := splitSegments(reqPath)

	if prefixGrant {
		if len(reqSegs) < len(permSegs) {
			return false
		}
	} else if len(reqSegs) != len(permSegs) {
		return false
	}

	for i, seg := range permSegs {
		if !segMatch(seg, reqSegs[i]) {
			return false
		}
	}
	return true
}

// segMatch 单段匹配：":x" 段通配（请求段非空即可），其余字面全等。
func segMatch(permSeg, reqSeg string) bool {
	if strings.HasPrefix(permSeg, ":") {
		return len(reqSeg) > 0
	}
	return permSeg == reqSeg
}

// splitSegments 按斜杠切段（去首尾空段）。
func splitSegments(p string) []string {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}
