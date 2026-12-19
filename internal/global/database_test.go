// Package global_test 验证 db_span 接线：initDB 组装连接时把 telemetry.GormPlugin
// 经 dbutil.WithGORMPlugin 注入——DbSpan 开时连接带 "otel:db" 插件（查询
// callback 链含 otel:db:* 锚点），关时不注入。sqlite 内存连接直跑真实
// InitDataBase 装配路径（redis/locker/cache 关闭绕开外部依赖）。
package global_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/telemetry"
	"server-api/testhelper"
)

// TestInitDBInjectsGormPluginWhenDbSpan 内存态改写 [app.trace]/[data] 后走
// global.InitDataBase（sqlite 内存连接）：连接插件注册表与查询 callback 链
// 是否含 otel:db 随 DbSpan 开关两态。
func TestInitDBInjectsGormPluginWhenDbSpan(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}

	c := config.Current()
	require.NotEmpty(t, c.Data.Persistent.Connects, "配置须含至少一条持久化连接供测试改写")

	// 快照并还原内存态配置（Connects 元素为未导出类型，逐字段取值快照）
	origData, origTrace := c.Data, c.App.Trace
	origConn := c.Data.Persistent.Connects[0]
	defer func() {
		c.Data = origData
		c.App.Trace = origTrace
		c.Data.Persistent.Connects[0] = origConn
	}()

	// sqlite 内存连接 + redis/locker/cache 关闭：initDB 装配不依赖外部服务
	c.Data.Persistent.Enabled = true
	c.Data.Redis.Enabled = false
	c.Data.Locker.Enabled = false
	c.Data.Cache.Enabled = false

	cases := []struct {
		name       string
		dbSpan     bool
		wantPlugin bool
	}{
		{"dbspan_on", true, true},
		{"dbspan_off", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer telemetry.Reset()

			c.App.Trace = config.Trace{Enabled: true, DbSpan: tc.dbSpan}
			require.NoError(t, telemetry.Init(), "装配 trace provider")

			// 连接名逐例且逐迭代唯一：dbutil 按名缓存连接、database.Register 查重
			// （-count=2 第二迭代同名即撞 duplicate registration）
			connName := fmt.Sprintf("otel-db-wiring-%s-%d", tc.name, time.Now().UnixNano())
			c.Data.Persistent.Connects[0].Name = connName
			c.Data.Persistent.Connects[0].Driver = "sqlite"
			c.Data.Persistent.Connects[0].Dsn = "file::memory:?cache=shared"

			require.NoError(t, global.InitDataBase())

			db, err := global.Database().Get(connName)
			require.NoError(t, err)

			_, hasPlugin := db.Plugins["otel:db"]
			assert.Equal(t, tc.wantPlugin, hasPlugin, "otel:db 插件注入应随 DbSpan 开关")
			assert.Equal(t, tc.wantPlugin, db.Callback().Query().Get("otel:db:query:before") != nil,
				"查询 callback 链 otel:db:query:before 应随 DbSpan 开关")
		})
	}
}

// TestSessionRedisDBDefaults 会话 Redis DB 缺省守护：initRedis 装配用户端/
// 管理端会话客户端所读的两个取值方法，[server.<port>.session].db 未配置（0）
// 时取缺省 10/11（键空间按端口隔离——同一用户两端登录互不顶号），显式
// 配置原值透传。
func TestSessionRedisDBDefaults(t *testing.T) {
	if err := testhelper.SetupTest(); err != nil {
		t.Fatalf("SetupTest 失败: %v", err)
	}

	c := config.Current()
	savedUser, savedAdmin := c.Server.User.Session.DB, c.Server.Admin.Session.DB
	t.Cleanup(func() {
		c.Server.User.Session.DB = savedUser
		c.Server.Admin.Session.DB = savedAdmin
	})

	c.Server.User.Session.DB = 0
	c.Server.Admin.Session.DB = 0
	assert.Equal(t, 10, c.UserSessionRedisDB(), "user 会话 DB 未配置应取缺省 10")
	assert.Equal(t, 11, c.AdminSessionRedisDB(), "admin 会话 DB 未配置应取缺省 11")

	c.Server.User.Session.DB = 5
	c.Server.Admin.Session.DB = 6
	assert.Equal(t, 5, c.UserSessionRedisDB(), "显式配置原值透传")
	assert.Equal(t, 6, c.AdminSessionRedisDB(), "显式配置原值透传")
}
