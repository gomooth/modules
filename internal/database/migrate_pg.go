package database

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/gomooth/framework/dberror"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

const (
	// pgTouchFunc 库内共享的 updated_at 触发器函数名（已存在则不覆盖）。
	pgTouchFunc = "gorm_set_updated_at"
	// pgTouchTrigger 每表挂接的 BEFORE UPDATE 触发器名（PG 触发器名为表内命名空间）。
	pgTouchTrigger = "gorm_set_updated_at"
	// pgUpdatedAtColumn 触发器维护的时间列名。
	pgUpdatedAtColumn = "updated_at"
)

const pgTouchFuncSQL = `CREATE FUNCTION gorm_set_updated_at() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW IS DISTINCT FROM OLD AND NEW.updated_at IS NOT DISTINCT FROM OLD.updated_at THEN
        NEW.updated_at := CURRENT_TIMESTAMP;
    END IF;
    RETURN NEW;
END
$$`

// parseModel 解析模型 schema（不复用全局缓存，保持迁移期解析纯净）。
func parseModel(db *gorm.DB, model any) (*schema.Schema, error) {
	s, err := schema.Parse(model, &sync.Map{}, db.NamingStrategy)
	if err != nil {
		return nil, fmt.Errorf("parse model %T failed: %w", model, err)
	}
	return s, nil
}

// commentTablePostgreSQL 经 COMMENT ON TABLE 落表注释。
// PostgreSQL 的 COMMENT 不接受绑定参数：表名经 clause.Table 内联为带引号标识符，
// 注释文本经驱动 Explain 内联为转义字面量（列注释由 postgres 驱动原生发出）。
func commentTablePostgreSQL(db *gorm.DB, model any, comment string) error {
	s, err := parseModel(db, model)
	if err != nil {
		return err
	}
	if err := db.Exec("COMMENT ON TABLE ? IS ?", clause.Table{Name: s.Table},
		gorm.Expr(db.Dialector.Explain("$1", comment))).Error; err != nil {
		return fmt.Errorf("comment table %s failed: %w", s.Table, err)
	}
	return nil
}

// ensureTouchFunction 确保当前 search_path 下存在共享触发器函数 gorm_set_updated_at()。
// 已存在时不覆盖；并发首次建库若后到者撞重复定义或唯一键冲突，则复查确认存在即视为成功。
func ensureTouchFunction(db *gorm.DB) error {
	const checkSQL = "SELECT to_regprocedure('gorm_set_updated_at()') IS NOT NULL"

	var exists bool
	if err := db.Raw(checkSQL).Scan(&exists).Error; err != nil {
		return fmt.Errorf("create function %s failed: %w", pgTouchFunc, err)
	}
	if exists {
		return nil
	}

	if err := db.Exec(pgTouchFuncSQL).Error; err != nil {
		if isPGAlreadyExists(err) {
			var recheck bool
			if checkErr := db.Raw(checkSQL).Scan(&recheck).Error; checkErr == nil && recheck {
				return nil
			}
		}
		return fmt.Errorf("create function %s failed: %w", pgTouchFunc, err)
	}
	return nil
}

// isPGAlreadyExists 判定是否为并发首建触发器函数时的已存在错误：
// 23505（唯一键冲突）或 42723（同名同参函数已定义）。
func isPGAlreadyExists(err error) bool {
	if err == nil {
		return false
	}
	if dberror.IsDuplicateEntry(err) {
		return true
	}
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) {
		code := pgErr.SQLState()
		return code == "42723" || code == "23505"
	}
	return false
}

// patchTimeColumnsPostgreSQL 为含 updated_at 列的表挂载幂等 BEFORE UPDATE 触发器
// （需要 PostgreSQL 14+ 的 CREATE OR REPLACE TRIGGER）；无 updated_at 列的表跳过。
func patchTimeColumnsPostgreSQL(db *gorm.DB, model any) error {
	s, err := parseModel(db, model)
	if err != nil {
		return err
	}
	if s.LookUpField(pgUpdatedAtColumn) == nil {
		return nil
	}
	if err := ensureTouchFunction(db); err != nil {
		return err
	}
	if err := db.Exec("CREATE OR REPLACE TRIGGER "+pgTouchTrigger+
		" BEFORE UPDATE ON ? FOR EACH ROW EXECUTE FUNCTION "+pgTouchFunc+"()",
		clause.Table{Name: s.Table}).Error; err != nil {
		return fmt.Errorf("time-columns patch %s failed: %w", s.Table, err)
	}
	return nil
}

// alignSequencePostgreSQL 把自增主键序列对齐到「当前最大 id + 1」（空表复位到 2——
// id 1 保留给种子管理员，迁移层保证新建表的自增起点不小于 2）。
// 表名实参带双引号防止大小写折叠，列名实参不带引号以匹配 pg_get_serial_sequence 语义。
func alignSequencePostgreSQL(db *gorm.DB, model any) error {
	s, err := parseModel(db, model)
	if err != nil {
		return err
	}
	pk := s.PrioritizedPrimaryField
	if pk == nil || pk.DBName == "" || !pk.AutoIncrement {
		return nil
	}

	table := `"` + strings.ReplaceAll(s.Table, `"`, `""`) + `"`
	if err := db.Exec("SELECT setval(pg_get_serial_sequence(?, ?), COALESCE((SELECT MAX(?) FROM ?), 1) + 1, false)",
		table, pk.DBName, clause.Column{Name: pk.DBName}, clause.Table{Name: s.Table}).Error; err != nil {
		return fmt.Errorf("align sequence %s failed: %w", s.Table, err)
	}
	return nil
}
