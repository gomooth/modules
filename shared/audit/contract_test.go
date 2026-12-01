package audit

import "testing"

// TestIdentityKeyValue 键值钉死：写侧（account guard 链尾）与读侧（audit
// 模块采集中间件）共用本常量后，gin context 键值漂移 = 身份静默丢失——
// 值变更必须经两侧共同评审，此处以断言锁住。
func TestIdentityKeyValue(t *testing.T) {
	if IdentityKey != "audit_identity" {
		t.Fatalf("IdentityKey = %q, want %q", IdentityKey, "audit_identity")
	}
	id := Identity{UserID: 7, Account: "a@t.com", Role: "admin"}
	if id.UserID != 7 || id.Account != "a@t.com" || id.Role != "admin" {
		t.Fatalf("Identity 字段形态漂移: %+v", id)
	}
}
