package database_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"server-api/internal/database"
)

// TestEscapeLike LIKE 通配符转义的纯单测（notes.md 守护锚）：三字符各一、
// 空串、叠加序（替换序先转义符自身——漏转义符自身则 !% 得 !!%、序错则
// !!!!%，均非 !!!%）。
func TestEscapeLike(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"无特殊字符", "abc", "abc"},
		{"空串", "", ""},
		{"百分号", "%", "!%"},
		{"下划线", "_", "!_"},
		{"转义符自身", "!", "!!"},
		{"叠加序", "!%", "!!!%"},
		{"混合", "a!b_c%d", "a!!b!_c!%d"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, database.EscapeLike(c.in), "in=%q", c.in)
		})
	}

	// 配对子句常量钉住：转义符与子句成对导出，调用方不得各写字面量
	assert.Equal(t, "ESCAPE '!'", database.LikeEscapeClause)
}

// likeProbe 配对探针模型（单名称列）。
type likeProbe struct {
	ID   uint `gorm:"primaryKey"`
	Name string
}

func (*likeProbe) TableName() string { return "like_probe" }

// TestEscapeLikePairedWithClause EscapeLike 与 LikeEscapeClause 的 DB 级配对
// 探针：转义后的参数经 LIKE … ESCAPE '!' 按字面匹配——用户输入的 % 与 _ 不
// 展开为通配符（kw=% 恰命中含字面 % 的一行，而非全表），正常模糊仍生效。
// sqlite 常跑；PG 门控子用例（方言门控照 pgTestDB：short 跳过 + SkipUnlessDialect）。
func TestEscapeLikePairedWithClause(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		runLikePairingProbe(t, newProbeDB(t))
	})

	t.Run("postgres", func(t *testing.T) {
		runLikePairingProbe(t, pgTestDB(t))
	})
}

// runLikePairingProbe 落 plain、50%off、under_score、a!b 四行后按关键字查询，
// 断言通配符按字面匹配、普通模糊不受影响。探针表随 Cleanup 删除。
func runLikePairingProbe(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&likeProbe{}))
	t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&likeProbe{})) })

	for _, name := range []string{"plain", "50%off", "under_score", "a!b"} {
		require.NoError(t, db.Create(&likeProbe{Name: name}).Error)
	}

	names := func(kw string) []string {
		t.Helper()
		var rows []likeProbe
		require.NoError(t, db.Where("name LIKE ? "+database.LikeEscapeClause,
			"%"+database.EscapeLike(kw)+"%").Order("id ASC").Find(&rows).Error)
		got := make([]string, 0, len(rows))
		for _, r := range rows {
			got = append(got, r.Name)
		}
		return got
	}

	assert.Equal(t, []string{"50%off"}, names("%"), "kw=% 应按字面匹配，恰命中含字面 % 的一行（不转义即全表通配）")
	assert.Equal(t, []string{"under_score"}, names("_"), "kw=_ 应按字面匹配，恰命中 under_score")
	assert.Equal(t, []string{"a!b"}, names("!"), "kw=! 应按字面匹配，恰命中 a!b")
	assert.Equal(t, []string{"50%off"}, names("off"), "普通模糊子串仍应生效")
}
