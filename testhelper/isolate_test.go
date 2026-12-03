package testhelper

import (
	"strings"
	"testing"
)

func TestDeriveMySQLDSN(t *testing.T) {
	in := "root:@tcp(127.0.0.1:3306)/gomooth_platform?charset=utf8mb4&parseTime=true&loc=Local"
	got, err := deriveMySQLDSN(in, 4321)
	if err != nil {
		t.Fatalf("derive err: %v", err)
	}
	if !strings.HasSuffix(got.db, "_t4321") || !strings.Contains(got.db, "gomooth_platform") {
		t.Errorf("db name = %q, want gomooth_platform_t4321", got.db)
	}
	if !strings.Contains(got.dsn, "/gomooth_platform_t4321?") {
		t.Errorf("dsn = %q, want derived db in dsn", got.dsn)
	}
	if !strings.Contains(got.dsn, "charset=utf8mb4") {
		t.Errorf("dsn = %q, params must be preserved", got.dsn)
	}
	if strings.Contains(got.admin, "_t4321") {
		t.Errorf("admin dsn = %q, must keep base db empty", got.admin)
	}
}

func TestDeriveMySQLDSNIdempotent(t *testing.T) {
	// 幂等语义：已派生形态再次派生不再追加后缀（FormatDSN 会规范化
	// 空密码等写法，故按库名后缀份数断言而非逐字节相等）
	in := "root:@tcp(127.0.0.1:3306)/gomooth_platform_t4321?charset=utf8mb4"
	got, err := deriveMySQLDSN(in, 4321)
	if err != nil {
		t.Fatalf("derive err: %v", err)
	}
	if got.db != "gomooth_platform_t4321" {
		t.Errorf("db = %q, want gomooth_platform_t4321", got.db)
	}
	if strings.Count(got.dsn, "_t4321") != 1 {
		t.Errorf("dsn = %q, suffix must appear exactly once", got.dsn)
	}
}

func TestDeriveSQLiteDSN(t *testing.T) {
	got := deriveSQLiteDSN("storage/db/platform.db", 77)
	if got != "storage/db/platform_t77.db" {
		t.Errorf("sqlite dsn = %q, want storage/db/platform_t77.db", got)
	}
	// 幂等：已派生形态不二次追加
	if again := deriveSQLiteDSN(got, 77); again != got {
		t.Errorf("second derive = %q, want no-op", again)
	}
}

func TestDerivedRedisDB(t *testing.T) {
	for _, c := range []struct {
		slot int64
		want int
	}{
		{0, 5}, {1, 6}, {10, 15}, {11, 5}, {12, 6},
	} {
		if got := derivedRedisDB(c.slot); got != c.want {
			t.Errorf("derivedRedisDB(%d) = %d, want %d", c.slot, got, c.want)
		}
	}
}
