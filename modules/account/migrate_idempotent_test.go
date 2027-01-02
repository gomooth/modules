package account

import (
	"context"
	"strings"
	"testing"

	"github.com/gomooth/utils/userutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/model"
	"server-api/testhelper"
)

// TestMigrateIdempotentWithData 迁移幂等守护（sqlite 专属）：表内已有数据时
// 再跑一次 migrate 不得重建任何表——比对 sqlite_master 全部建表语句逐字不变、
// schema_version 增量不超视图重建底噪，且依赖视图 vw_users 仍可查。驱动按
// 首行值回推列长度曾让二次 AutoMigrate 假判列差异而重建表、撞依赖视图。
func TestMigrateIdempotentWithData(t *testing.T) {
	testhelper.SkipUnlessDialect(t, "sqlite")
	// SkipUnlessDialect 按配置文件声明判定（example 声明 sqlite 即放行），而 PG 档
	// 注入（PG_TEST_DSN）已把 dbName() 连接切成 postgres——本用例经该连接查
	// sqlite_master，门控须再看生效驱动
	if driver := platformConnectDriver(); !strings.EqualFold(strings.TrimSpace(driver), "sqlite") {
		t.Skipf("skip sqlite-specific cases: %s 连接当前生效驱动是 %s（方言档注入已切换）", dbName(), driver)
	}

	ctx := context.Background()
	db, err := global.Database().Get(dbName())
	require.NoError(t, err)

	// 装表建视图（用例自理，模板树 account 包形态；全包跑时此步幂等）
	require.NoError(t, migrate(ctx))

	// 自造数据：不依赖种子管理员（example 配置的密码缺省为空时种子不落）
	account := "migrate_idempotent_acc"
	require.NoError(t, dao.RemoveUserByAccountForTest(account))
	t.Cleanup(func() { require.NoError(t, dao.RemoveUserByAccountForTest(account)) })
	pwdHash, err := userutil.Sum("idempotent-pass-123")
	require.NoError(t, err)
	record := &model.User{
		Account:      account,
		Nickname:     "迁移幂等",
		Password:     pwdHash,
		State:        1,
		CheckedGenre: uint8(RoleUser),
	}
	require.NoError(t, dao.NewUser().Create(ctx, []int8{int8(RoleUser)}, record,
		&model.UserStat{FromPlatformID: attr.UserFromPlatformAccount}))

	tableDDLs := func() map[string]string {
		type row struct {
			Name string
			SQL  string
		}
		var rows []row
		require.NoError(t, db.Raw("SELECT name, sql FROM sqlite_master WHERE type = 'table' ORDER BY name").Scan(&rows).Error)
		out := make(map[string]string, len(rows))
		for _, r := range rows {
			out[r.Name] = r.SQL
		}
		return out
	}
	// schema_version 增量判别：DDL 逐字比对抓不住「重建产物与原表逐字相同」的
	// 静默重建（列长度判别回归的形态），而 version 只在 DDL 时递增。migrate 链的
	// 视图每次 DROP+CREATE 重建属设计行为（增量恒 2），表重建至少再 +4——取
	// 阈值断言而非相等（SQLite 的 DROP 后按原名 CREATE 会复用刚释放的根页，
	// rootpage 判别对静默重建无效，已实证弃用）。
	schemaVersion := func() int64 {
		var v int64
		require.NoError(t, db.Raw("PRAGMA schema_version").Scan(&v).Error)
		return v
	}
	before := tableDDLs()
	require.Contains(t, before, "users")
	versionBefore := schemaVersion()

	require.NoError(t, migrate(ctx), "有数据时二次迁移不得失败")

	assert.LessOrEqual(t, schemaVersion()-versionBefore, int64(2), "二次迁移不得重建任何表（增量须不超视图重建底噪 2；表重建至少再 +4）")
	assert.Equal(t, before, tableDDLs(), "二次迁移不得重建任何表")
	var viewRows int64
	require.NoError(t, db.Raw("SELECT count(*) FROM vw_users").Scan(&viewRows).Error)
	assert.Positive(t, viewRows, "依赖视图须仍可查询")
}

// platformConnectDriver 返回 dbName() 连接在当前内存态配置里的生效驱动
// （PG 档注入改写后的值；未配置返回空串）。
func platformConnectDriver() string {
	for i := range config.Current().Data.Persistent.Connects {
		if config.Current().Data.Persistent.Connects[i].Name == dbName() {
			return config.Current().Data.Persistent.Connects[i].Driver
		}
	}
	return ""
}
