package testhelper

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// 夹具连接段：type/dsn 与 [data.persistent.connects] 的解码键一致（Driver 的
// toml 键为 type）。
const (
	pgConnectFixture    = "\n[[data.persistent.connects]]\nname = \"pg\"\ntype = \"postgres\"\ndsn = \"postgres://cfg:pw@127.0.0.1:5432/qst_test\"\n"
	mysqlConnectFixture = "\n[[data.persistent.connects]]\nname = \"biz\"\ntype = \"mysql\"\ndsn = \"u:p@tcp(127.0.0.1:3306)/b\"\n"
)

// writeDialectConfig 写最小测试配置夹具（t.TempDir，不依赖仓内真实 config.toml），
// 经 TEST_CONFIG_PATH（既有查找顺序最高优先级）喂给方言判定。
func writeDialectConfig(t *testing.T, connects string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := "[app]\nsecret = \"s\"\n" + connects
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写配置夹具失败: %v", err)
	}
	return path
}

// dialectStubT 是 testingT 的桩实现，记录跳过调用供断言。
type dialectStubT struct {
	skipped bool
	message string
}

func (s *dialectStubT) Skip(args ...any) { s.skipped, s.message = true, fmt.Sprint(args...) }
func (s *dialectStubT) Skipf(format string, args ...any) {
	s.skipped, s.message = true, fmt.Sprintf(format, args...)
}

// TestDialectEnabled_PGDSNMatrix 四组合矩阵：配置含/不含 postgres ×
// PG_TEST_DSN 有/无。口径：配置声明即开启；postgres 另认 PG_TEST_DSN（显式
// 连接串不受配置声明限制，取串次序与 setup 的 PostgreSQL 档切换一致）；TestDSN
// 的取串优先级与开启判定一致。
func TestDialectEnabled_PGDSNMatrix(t *testing.T) {
	const envDSN = "postgres://env:pw@10.0.0.9:5432/pg"
	cases := []struct {
		name        string
		connects    string
		pgDSN       string
		wantEnabled bool
		wantDSN     string
	}{
		{"声明+环境串", pgConnectFixture, envDSN, true, envDSN},
		{"仅声明", pgConnectFixture, "", true, "postgres://cfg:pw@127.0.0.1:5432/qst_test"},
		{"仅环境串", "", envDSN, true, envDSN},
		{"都未给", "", "", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TEST_CONFIG_PATH", writeDialectConfig(t, tc.connects))
			t.Setenv("PG_TEST_DSN", tc.pgDSN) // 空串按未给处理

			enabled, err := DialectEnabled("postgres")
			if err != nil {
				t.Fatalf("DialectEnabled(postgres) 返回错误: %v", err)
			}
			if enabled != tc.wantEnabled {
				t.Fatalf("DialectEnabled(postgres) = %v, 期望 %v", enabled, tc.wantEnabled)
			}
			if got := TestDSN("postgres"); got != tc.wantDSN {
				t.Fatalf("TestDSN(postgres) = %q, 期望 %q", got, tc.wantDSN)
			}
		})
	}
}

// TestDialectEnabled_OtherDrivers 非 postgres 方言只认配置声明：声明即开启、
// TestDSN 取该驱动首个连接的连接串；未声明驱动判定关闭、连接串为空。
func TestDialectEnabled_OtherDrivers(t *testing.T) {
	t.Setenv("TEST_CONFIG_PATH", writeDialectConfig(t, mysqlConnectFixture))
	t.Setenv("PG_TEST_DSN", "") // 与 postgres 无关，置空排除干扰

	enabled, err := DialectEnabled("mysql")
	if err != nil {
		t.Fatalf("DialectEnabled(mysql) 返回错误: %v", err)
	}
	if !enabled {
		t.Fatal("DialectEnabled(mysql) = false, 期望 true（配置已声明）")
	}
	if got := TestDSN("mysql"); got != "u:p@tcp(127.0.0.1:3306)/b" {
		t.Fatalf("TestDSN(mysql) = %q, 期望配置声明串", got)
	}
	// 入参带空白与开启判定同口径（HasDriver 对入参归一化）：判定 true 的入参
	// 取串不得落空
	if got := TestDSN(" MYSQL "); got != "u:p@tcp(127.0.0.1:3306)/b" {
		t.Fatalf("TestDSN(\" MYSQL \") = %q, 期望配置声明串", got)
	}

	if enabled, err := DialectEnabled("oracle"); err != nil || enabled {
		t.Fatalf("DialectEnabled(oracle) = (%v, %v), 期望 (false, nil)", enabled, err)
	}
	if got := TestDSN("oracle"); got != "" {
		t.Fatalf("TestDSN(oracle) = %q, 期望空串", got)
	}
}

// TestSkipUnlessDialect 门前的惯用形态：声明方言不跳过、未声明方跳过并留
// 可诊断消息。
func TestSkipUnlessDialect(t *testing.T) {
	t.Setenv("TEST_CONFIG_PATH", writeDialectConfig(t, mysqlConnectFixture))
	t.Setenv("PG_TEST_DSN", "")

	declared := &dialectStubT{}
	SkipUnlessDialect(declared, "mysql")
	if declared.skipped {
		t.Fatalf("已声明驱动不应跳过, 消息: %s", declared.message)
	}

	missing := &dialectStubT{}
	SkipUnlessDialect(missing, "oracle")
	if !missing.skipped {
		t.Fatal("未声明驱动应跳过")
	}
	if missing.message == "" {
		t.Fatal("跳过消息不应为空")
	}
}

// TestDialectEnabled_NoConfigWithEnvDSN 全候选落空形态（CI fresh clone、本地
// 尚无 config.toml 的极端等价）：TEST_CONFIG_PATH 指向不存在的文件，且 CWD
// 挪出仓外使根候选与 example 回退一并落空——只挪 TEST_CONFIG_PATH 的话，本地
// 已建 config.toml 的开发机仍会被项目根候选命中，测不出该形态。配置加载彻底
// 不可用时 postgres 仍认 PG_TEST_DSN 显式注入：环境串判定先于配置加载，PG
// 套件不得因配置缺失被静默 skip 成绿灯。
func TestDialectEnabled_NoConfigWithEnvDSN(t *testing.T) {
	t.Chdir(t.TempDir()) // findProjectRoot 自 CWD 起找不到 go.mod，根候选与 example 回退全落空
	t.Setenv("TEST_CONFIG_PATH", filepath.Join(t.TempDir(), "nonexistent.toml"))
	t.Setenv("PG_TEST_DSN", "postgres://probe:probe@127.0.0.1:5432/pg")

	enabled, err := DialectEnabled("postgres")
	if err != nil {
		t.Fatalf("无配置形态下 DialectEnabled(postgres) 返回错误: %v", err)
	}
	if !enabled {
		t.Fatal("无配置形态 + PG_TEST_DSN 注入，DialectEnabled(postgres) = false, 期望 true")
	}
	if got := TestDSN("postgres"); got != "postgres://probe:probe@127.0.0.1:5432/pg" {
		t.Fatalf("TestDSN(postgres) = %q, 期望环境注入串", got)
	}
}
