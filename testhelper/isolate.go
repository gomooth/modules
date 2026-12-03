package testhelper

// 进程级隔离：跨包并行测试（go test 每包一进程）对共享库与缓存键的
// 竞争在此结构性消除——MySQL/sqlite 派生本进程独占库（文件），Redis
// cache/主连接/locker 派生独占 db。派生名带 `_t<pid>`，异常 kill 的
// 残留可按前缀手动清扫；正常路径 Cleanup 收尾自删。

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	gomysql "github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"

	"server-api/internal/config"
	"server-api/internal/global"
)

const (
	// testDSNSuffix 派生名后缀形态（_t<进程号>）
	testDSNSuffix = "_t"
	// testRedisSlotKey slot 原子取号键（db 0 管理键，业务键空间无交集）
	testRedisSlotKey = "testhelper:db:slot"
	// derivedRedisBase / derivedRedisWindow Redis 派生 db 窗口（5-15）：
	// 测试态专用；slot 经取号原子分配，go test 包并行默认 GOMAXPROCS，
	// 11 窗口不回绕
	derivedRedisBase = 5
)

var (
	isolatedMySQLDB   string // 派生 MySQL 库名（Cleanup 收尾 DROP）
	isolatedSQLiteDSN string // 派生 sqlite 文件 DSN（Cleanup 收尾删除）
)

// derivedDSN MySQL 派生结果：dsn 为改写后连接串、db 为派生库名、
// admin 为无库名管理串（建库/删库用）。
type derivedDSN struct {
	dsn   string
	db    string
	admin string
}

// deriveMySQLDSN 派生本进程独占库的 MySQL DSN（幂等：已派生形态原样返回）。
func deriveMySQLDSN(dsn string, pid int) (derivedDSN, error) {
	cfg, err := gomysql.ParseDSN(dsn)
	if err != nil {
		return derivedDSN{}, fmt.Errorf("解析 MySQL DSN 失败: %w", err)
	}
	name := cfg.DBName
	if suffix := fmt.Sprintf("%s%d", testDSNSuffix, pid); !strings.HasSuffix(name, suffix) {
		name = name + suffix
	}
	derived := *cfg
	derived.DBName = name
	admin := *cfg
	admin.DBName = ""
	return derivedDSN{
		dsn:   derived.FormatDSN(),
		db:    name,
		admin: admin.FormatDSN(),
	}, nil
}

// deriveSQLiteDSN 派生本进程独占的 sqlite 文件（幂等）。
func deriveSQLiteDSN(dsn string, pid int) string {
	if strings.Contains(dsn, "memory:") {
		return dsn // 内存库天然进程隔离
	}
	suffix := fmt.Sprintf("%s%d", testDSNSuffix, pid)
	ext := ".db"
	stem := strings.TrimSuffix(dsn, ext)
	if strings.HasSuffix(stem, suffix) {
		return dsn
	}
	return stem + suffix + ext
}

// derivedRedisDB slot → 派生 db（5-15 窗口回绕取余）。
func derivedRedisDB(slot int64) int {
	return derivedRedisBase + int(slot)%11
}

// isolateTestProcess 改写内存态配置为本进程独占形态（配置已载入、
// 基础设施未初始化时调用一次；幂等）。MySQL 先建库再改 DSN，Redis
// 经 db 0 原子取号派生 db——cache/主连接/locker 同 slot（键空间前缀
// 不同无冲突），stateful 会话不在测试态路径。
func isolateTestProcess() error {
	pid := os.Getpid()
	c := config.Current()

	for i := range c.Data.Persistent.Connects {
		conn := &c.Data.Persistent.Connects[i]
		switch strings.ToLower(conn.Driver) {
		case "mysql":
			d, err := deriveMySQLDSN(conn.Dsn, pid)
			if err != nil {
				return err
			}
			if err := ensureMySQLDatabase(d.admin, d.db); err != nil {
				return err
			}
			conn.Dsn = d.dsn
			isolatedMySQLDB = d.db
			isolatedAdminDSN = d.admin
		case "sqlite":
			dsn := deriveSQLiteDSN(conn.Dsn, pid)
			if dsn != conn.Dsn {
				if base := strings.TrimSuffix(dsn, ".db"); base != dsn {
					_ = os.Remove(dsn) // 上轮异常残留同名清理（CreateDatabase 语义）
				}
			}
			conn.Dsn = dsn
			isolatedSQLiteDSN = dsn
		}
	}

	slot, err := redisTestSlot(c)
	if err != nil {
		return fmt.Errorf("Redis 取号失败（隔离不可用）: %w", err)
	}
	db := derivedRedisDB(slot)
	c.Data.Redis.DB = db
	if c.Data.Cache.Enabled {
		c.Data.Cache.Redis.DB = db
	}
	if c.Data.Locker.Enabled {
		c.Data.Locker.Redis.DB = db
	}
	global.Log.Debug("test process isolated", "pid", pid, "mysql", isolatedMySQLDB, "redis_db", db)
	return nil
}

// isolatedAdminDSN 派生库的管理串（Cleanup 收尾 DROP 用）。
var isolatedAdminDSN string

// ensureMySQLDatabase CREATE DATABASE IF NOT EXISTS（管理连接即开即关）。
func ensureMySQLDatabase(adminDSN, name string) error {
	db, err := sql.Open("mysql", adminDSN)
	if err != nil {
		return fmt.Errorf("管理连接打开失败: %w", err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, "CREATE DATABASE IF NOT EXISTS `"+name+"`"); err != nil {
		return fmt.Errorf("建库 %s 失败: %w", name, err)
	}
	return nil
}

// dropMySQLDatabase DROP 派生库（收尾；失败仅记录——残留手动清扫）。
func dropMySQLDatabase() {
	if isolatedMySQLDB == "" || isolatedAdminDSN == "" {
		return
	}
	db, err := sql.Open("mysql", isolatedAdminDSN)
	if err != nil {
		return
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, "DROP DATABASE IF EXISTS `"+isolatedMySQLDB+"`"); err != nil {
		log.Printf("test isolate: drop %s failed: %v", isolatedMySQLDB, err)
	}
}

// redisTestSlot 经 db 0 管理键原子取号（INCR 永续递增，回绕由窗口取余吸收）。
func redisTestSlot(c *config.ProjectConfig) (int64, error) {
	rc := c.Data.Redis
	rdb := redis.NewClient(&redis.Options{Addr: rc.Addr, Password: rc.Password, DB: 0})
	defer rdb.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return rdb.Incr(ctx, testRedisSlotKey).Result()
}

// cleanupIsolation 进程隔离收尾（Cleanup 在全局 Release 之后调用——
// 连接已关，DROP/删文件用独立连接与文件系统操作）。
func cleanupIsolation() {
	dropMySQLDatabase()
	if isolatedSQLiteDSN != "" {
		_ = os.Remove(isolatedSQLiteDSN)
	}
}
