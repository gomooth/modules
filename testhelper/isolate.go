package testhelper

// 进程级隔离：跨包并行测试（go test 每包一进程）对共享库与缓存键的
// 竞争在此结构性消除——MySQL/sqlite 派生本进程独占库（文件），PostgreSQL
// 派生本进程独占 schema，Redis 主连接/cache/locker 与 MQ 两端（consumer/
// producer）派生独占 db。派生名带 `_t<pid>`（PostgreSQL schema 为
// `test_t<pid>`），异常 kill 的残留可按前缀手动清扫；正常路径 Cleanup
// 收尾自删。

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
	// testSchemaPrefix PostgreSQL 派生 schema 前缀（形态 test_t<进程号>）
	testSchemaPrefix = "test_t"
	// testRedisSlotKey slot 原子取号键（db 0 管理键，业务键空间无交集）
	testRedisSlotKey = "testhelper:db:slot"
	// derivedRedisBase / derivedRedisWindow Redis 派生 db 窗口（5-15）：
	// 测试态专用；slot 经取号原子分配，go test 包并行默认 GOMAXPROCS，
	// 11 窗口不回绕
	derivedRedisBase = 5
)

var (
	isolatedMySQLDB     string              // 派生 MySQL 库名（Cleanup 收尾 DROP）
	isolatedSQLiteDSNs  map[string]struct{} // 派生 sqlite 文件 DSN 集合（本进程首次派生即入集合；Cleanup 收尾逐个删除）
	isolatedPGAdminDSNs []string            // 各 postgres 连接的原始连接串（Cleanup 收尾逐个 DROP schema）
	isolatedPGSchema    string              // 派生 PostgreSQL schema 名（test_t<进程号>）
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

// isolateSQLiteDSN 派生并登记 sqlite 文件 DSN：本进程首次派生该名时清理
// 上轮异常残留，重入（同进程每轮 setup 重解析配置回到原始 DSN）不删在用
// 文件——否则已打开的库句柄在删除后落为 SQLITE_READONLY。内存库不入集合、
// 不触文件系统。
func isolateSQLiteDSN(dsn string, pid int) string {
	derived := deriveSQLiteDSN(dsn, pid)
	if strings.Contains(derived, "memory:") {
		return derived
	}
	if _, ok := isolatedSQLiteDSNs[derived]; !ok {
		if base := strings.TrimSuffix(derived, ".db"); base != derived {
			_ = os.Remove(derived) // 本进程首次派生该名：清理上轮异常残留
		}
		if isolatedSQLiteDSNs == nil {
			isolatedSQLiteDSNs = make(map[string]struct{})
		}
		isolatedSQLiteDSNs[derived] = struct{}{}
	}
	return derived
}

// derivePostgreSQLDSN 派生本进程独占 schema 的 PostgreSQL DSN（幂等：已含
// 本进程 search_path 原样返回）。支持 key=value 与 postgres(ql):// URI 两种
// 形态；原串已含其他 search_path 时直接追加到末尾（驱动对重复键取后写者）。
func derivePostgreSQLDSN(dsn string, pid int) (schema, derived string) {
	schema = fmt.Sprintf("%s%d", testSchemaPrefix, pid)
	param := "search_path=" + schema
	if hasSearchPathParam(dsn, param) {
		return schema, dsn
	}

	trimmed := strings.TrimSpace(dsn)
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://") {
		base := strings.TrimRight(trimmed, "?&")
		sep := "?"
		if strings.Contains(base, "?") {
			sep = "&"
		}
		return schema, base + sep + param
	}
	return schema, trimmed + " " + param
}

// hasSearchPathParam 带边界匹配判断 DSN 是否已含完整参数项（避免 pid 前缀碰撞，
// 如 search_path=test_t4321 误命中 pid=432）。
func hasSearchPathParam(dsn, param string) bool {
	for start := 0; start < len(dsn); {
		idx := strings.Index(dsn[start:], param)
		if idx < 0 {
			return false
		}
		pos := start + idx
		end := pos + len(param)
		leftOK := pos == 0 || dsn[pos-1] == ' ' || dsn[pos-1] == '\t' || dsn[pos-1] == '?' || dsn[pos-1] == '&'
		rightOK := end == len(dsn) || dsn[end] == ' ' || dsn[end] == '\t' || dsn[end] == '&'
		if leftOK && rightOK {
			return true
		}
		start = pos + 1
	}
	return false
}

// derivedRedisDB slot → 派生 db（5-15 窗口回绕取余）。
func derivedRedisDB(slot int64) int {
	return derivedRedisBase + int(slot)%11
}

// isolateTestProcess 改写内存态配置为本进程独占形态（配置已载入、
// 基础设施未初始化时调用一次；幂等）。MySQL 先建库再改 DSN，Redis
// 经 db 0 原子取号派生 db——cache/主连接/locker/consumer/producer 同
// slot（键空间前缀不同无冲突），stateful 会话不在测试态路径。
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
			conn.Dsn = isolateSQLiteDSN(conn.Dsn, pid)
		case "postgres":
			schema, derived := derivePostgreSQLDSN(conn.Dsn, pid)
			if err := ensurePostgreSQLSchema(conn.Dsn, schema); err != nil {
				return err
			}
			isolatedPGAdminDSNs = append(isolatedPGAdminDSNs, conn.Dsn)
			isolatedPGSchema = schema
			conn.Dsn = derived
		}
	}

	slot, err := redisTestSlot(c)
	if err != nil {
		return fmt.Errorf("redis 取号失败（隔离不可用）: %w", err)
	}
	db := derivedRedisDB(slot)
	c.Data.Redis.DB = db
	// 具名连接（[[data.redis.connects]]）同 slot 派生：模块经 redis_connect
	// 取用的连接与主连接同进程共 slot——缺派生即跨包并行互删/串键（键空间
	// 前缀不同无冲突的段不在此列）
	for i := range c.Data.Redis.Connects {
		c.Data.Redis.Connects[i].DB = db
	}
	if c.Data.Cache.Enabled {
		c.Data.Cache.Redis.DB = db
	}
	if c.Data.Locker.Enabled {
		c.Data.Locker.Redis.DB = db
	}
	// MQ 两端同 slot：consumer/producer 的 redis 段与主连接共用派生 db，
	// 缺派生则多包并行经 MQ 的用例共用配置 db、同 topic 跨包串消息
	// （engine 非 redis 时不读该段，直接赋值无害）
	c.Consumer.Redis.DB = db
	c.Producer.Redis.DB = db
	global.Log.Debug("test process isolated", "pid", pid, "mysql", isolatedMySQLDB, "postgres_schema", isolatedPGSchema, "redis_db", db)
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
	defer func() { _ = db.Close() }()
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
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, "DROP DATABASE IF EXISTS `"+isolatedMySQLDB+"`"); err != nil {
		log.Printf("test isolate: drop %s failed: %v", isolatedMySQLDB, err)
	}
}

// quotePGIdent 为 PostgreSQL 标识符加双引号并将内部双引号加倍。
func quotePGIdent(ident string) string {
	return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
}

// ensurePostgreSQLSchema 在原连接指向的库内建本进程独占 schema（管理连接即开即关）。
// pgx 的 database/sql 驱动已随数据库连接装配链接进测试二进制，故此处不显式 import。
// 同名残留（上次异常退出的同号进程）先 DROP CASCADE 再建，确保干净起点。
func ensurePostgreSQLSchema(adminDSN, schema string) error {
	db, err := sql.Open("pgx", adminDSN)
	if err != nil {
		return fmt.Errorf("PostgreSQL 管理连接打开失败: %w", err)
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	quoted := quotePGIdent(schema)
	if _, err := db.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+quoted+" CASCADE"); err != nil {
		return fmt.Errorf("清理 schema %s 失败: %w", schema, err)
	}
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA "+quoted); err != nil {
		return fmt.Errorf("建 schema %s 失败: %w", schema, err)
	}
	return nil
}

// dropPostgreSQLSchemas DROP 派生 PostgreSQL schema（收尾；失败仅记录——残留手动清扫）。
func dropPostgreSQLSchemas() {
	if isolatedPGSchema == "" || len(isolatedPGAdminDSNs) == 0 {
		return
	}
	quoted := quotePGIdent(isolatedPGSchema)
	for _, adminDSN := range isolatedPGAdminDSNs {
		db, err := sql.Open("pgx", adminDSN)
		if err != nil {
			log.Printf("test isolate: drop schema %s failed: %v", isolatedPGSchema, err)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if _, err := db.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+quoted+" CASCADE"); err != nil {
			log.Printf("test isolate: drop schema %s failed: %v", isolatedPGSchema, err)
		}
		cancel()
		_ = db.Close()
	}
	isolatedPGAdminDSNs = nil
	isolatedPGSchema = ""
}

// redisTestSlot 经 db 0 管理键原子取号（INCR 永续递增，回绕由窗口取余吸收）。
func redisTestSlot(c *config.ProjectConfig) (int64, error) {
	rc := c.Data.Redis
	rdb := redis.NewClient(&redis.Options{Addr: rc.Addr, Password: rc.Password, DB: 0})
	defer func() { _ = rdb.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return rdb.Incr(ctx, testRedisSlotKey).Result()
}

// cleanupIsolation 进程隔离收尾（Cleanup 在全局 Release 之后调用——
// 连接已关，DROP/删文件用独立连接与文件系统操作）。
func cleanupIsolation() {
	dropMySQLDatabase()
	dropPostgreSQLSchemas()
	for dsn := range isolatedSQLiteDSNs {
		_ = os.Remove(dsn)
	}
	isolatedSQLiteDSNs = nil
}
