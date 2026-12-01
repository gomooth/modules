package bootstrap

import (
	"fmt"
	"testing"

	"server-api/internal/store/failedstore"
	"server-api/internal/store/langstore"
)

// TestPlatformMigrateTablesConstant 平台表集恒登记守护：audit_logs 表所有权
// 已迁 audit 模块（其门控用例在 modules/audit/migrate_gate_test.go）——
// 平台侧只剩 failedstore/langstore（防审计表静默漂移回平台）。
func TestPlatformMigrateTablesConstant(t *testing.T) {
	got := platformMigrateTables()
	want := []map[any]string{failedstore.MigrateTables(), langstore.MigrateTables()}
	if len(got) != len(want) {
		t.Fatalf("平台表集 want %d 组 got %d 组", len(want), len(got))
	}
	count := map[string]int{}
	for _, tables := range append(got, want...) {
		for table := range tables {
			count[fmt.Sprintf("%T", table)]++
		}
	}
	for name, c := range count {
		if c != 2 { // got 与 want 各出现一次
			t.Fatalf("表集不对称：%s 出现 %d 次（期望 got/want 各一次）", name, c)
		}
	}
}
