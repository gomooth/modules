package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"server-api/internal/registry"
)

// advisoryLockKey 版本化迁移的 PostgreSQL 会话级咨询锁键（两键形态的键一）：
// 加锁与解锁须同键（多进程对同一键互斥，故取常量而非派生值）；键二为当前
// schema 的哈希，运行期派生（见 acquireAdvisoryLock）。int32 对应咨询锁两键
// 形态的 int4 键类型。
const advisoryLockKey int32 = 7393991

// PostgreSQL 会话级咨询锁的有界等待参数。
const (
	// advisoryLockRetryInterval pg_try_advisory_lock 未取到锁时距下一次重试的间隔
	advisoryLockRetryInterval = 250 * time.Millisecond
	// advisoryLockWaitTimeout 取锁的总等待上限：超过即放弃并返回
	// ErrMigrationLockWaitTimeout（无上限的 pg_advisory_lock 会在持锁者异常时
	// 把启动进程永久挂起）
	advisoryLockWaitTimeout = 60 * time.Second
	// advisoryUnlockTimeout 解锁语句的总时长上限：解锁不随调用方 ctx 取消
	// （锁必须释放），但无上限的解锁会在网络黑洞上把启动/关闭流程一并挂死
	// ——超时（或失败）丢弃连接，会话级锁随连接关闭消亡
	advisoryUnlockTimeout = 5 * time.Second
)

// ErrMigrationLockWaitTimeout 迁移咨询锁等待超时哨兵（errors.Is 可判定）：
// 持锁者超过等待上限仍未释放（如另一进程的迁移卡死），本次启动放弃迁移并报错，
// 由部署侧的重启策略重试。
var ErrMigrationLockWaitTimeout = errors.New("migration lock wait timeout")

// ErrMigrationSkipped 迁移声明「本次跳过」的哨兵：Up 返回（或包裹）该错误时，
// 执行器回滚该迁移的事务、不写 schema_migrations、不计入 applied、不报错，
// 继续后续迁移——该迁移下次执行时重新参与判定。供「是否执行取决于启动态」
// 的迁移使用（如审计关闭时不建表，待开启后重启再建）。
var ErrMigrationSkipped = errors.New("migration skipped")

// ErrMigrationChecksumMismatch 迁移 checksum 与账本记录不符的哨兵（errors.Is
// 可判定）：账本已记非空 checksum 且与登记项（代码）的非空 checksum 不等——
// 同一迁移名下内容已变。forward-only 账本按名判定「已应用」：静默跳过会让
// 变更后的内容永不执行，静默重跑又违背「仅执行一次」，故执行器报错中止、交
// 人工裁决（变更另登新迁移名，或核对后把账本行 checksum 改回与代码一致）。
// 任一侧为空视为兼容（引入该列之前的旧记录、或登记项未填）。
var ErrMigrationChecksumMismatch = errors.New("migration checksum mismatch")

// schemaMigration 版本化迁移的应用记录（模型即 DDL 权威）：name 即迁移名，
// 一行 = 该迁移已应用；checksum 为应用时登记项声明的值（引入该列之前的旧
// 记录为空串）。
type schemaMigration struct {
	Name      string    `gorm:"column:name;size:191;primaryKey"`
	AppliedAt time.Time `gorm:"column:applied_at;not null"`
	Checksum  string    `gorm:"column:checksum;size:64;not null;default:''"`
}

// TableName 表名 schema_migrations。
func (schemaMigration) TableName() string { return "schema_migrations" }

// Migrator 版本化迁移执行器：forward-only——每个迁移仅在 schema_migrations
// 无其记录时执行一次，不提供回滚。应用记录表 schema_migrations 恒在
// recordDB 上；迁移本体在其目标连接（Run 入参）上执行。
type Migrator struct {
	recordDB *gorm.DB
	log      *slog.Logger
	// lockWaitTimeout 取咨询锁的总等待上限（构造时取 advisoryLockWaitTimeout；
	// 包内测试缩短它以验证超时路径）
	lockWaitTimeout time.Duration
	// unlockTimeout 解锁语句的总时长上限（构造时取 advisoryUnlockTimeout；
	// 包内测试缩短它以验证黑洞兜底路径）
	unlockTimeout time.Duration
}

// NewMigrator 构造迁移执行器：recordDB 为应用记录表所在的连接（platform）；
// log 为 nil 时回落 slog.Default()。
func NewMigrator(recordDB *gorm.DB, log *slog.Logger) *Migrator {
	if log == nil {
		log = slog.Default()
	}
	return &Migrator{recordDB: recordDB, log: log, lockWaitTimeout: advisoryLockWaitTimeout, unlockTimeout: advisoryUnlockTimeout}
}

// Run 按入参顺序在 target 上执行尚未应用的迁移，返回本次实际应用的迁移名
// （应用记录写 recordDB）。Up 返回（或包裹）ErrMigrationSkipped 的迁移不计入
// applied：该次执行回滚、不留痕，下次执行重新参与判定。账本已记非空 checksum
// 且与登记项的非空 checksum 不等时报 ErrMigrationChecksumMismatch 并中止。
//
// postgres 全程固定单连接（gorm Connection）：咨询锁是会话级，加锁、迁移与
// 解锁必须落在同一连接上，先取会话级咨询锁串行化并发执行者（api 与 worker
// 同时启动即并发迁移）。其它方言无会话锁、不固定连接——固定只是把一条连接
// 占满整个 Run（单连接池下同池其余读写全程排队），账本读写与认领事务按需从
// 池里取连接即可；sqlite 无咨询锁，靠认领行抢数据库写锁。
//
// target 与 recordDB 同库（同连接池）且方言 DDL 事务化（postgres/sqlite）时，
// Up 与其应用记录同事务成败；其余情形（跨库，或 mysql——DDL 隐式提交）记录
// 与执行不能同事务——记录事务先占位（未提交），Up 在 target 自己的事务里
// 执行并先行提交，记录随后提交：Up 失败则记录随占位事务回滚（不留痕）；
// 记录提交失败时 Up 已生效而未留痕，下次执行会重跑（迁移须幂等）。判定见
// sharesTransaction。不共享事务时 Up 从 target 的连接池另取连接执行——同库
// mysql 执行期占用同一连接池的两条连接；target 池容不下两条连接（单连接池）时
// 不预认领，退化为「Up 先提交、记录行后写」：撞主键即另一执行者已应用并记录，
// 按跳过处理、不计入 applied（并发执行者可能都跑一遍 Up——至少一次语义，见
// apply）。
func (m *Migrator) Run(ctx context.Context, target *gorm.DB, migrations []registry.Migration) (applied []string, err error) {
	if m.recordDB == nil {
		return nil, errors.New("migrator record db is nil")
	}
	if target == nil {
		return nil, errors.New("migrator target db is nil")
	}
	for i, mig := range migrations {
		if mig.Name == "" || mig.Up == nil {
			return nil, fmt.Errorf("migration at index %d invalid: name and up are required", i)
		}
	}
	sharedTx := sharesTransaction(dialectName(target), samePool(m.recordDB, target))
	record := m.recordDB.WithContext(ctx)

	if !isPostgres(m.recordDB) {
		applied, err = m.apply(ctx, record, target, sharedTx, migrations)
		return applied, err
	}
	// postgres：咨询锁是会话级，加锁、迁移与解锁须落在同一连接上——固定单连接执行
	err = record.Connection(func(conn *gorm.DB) error {
		unlock, lockErr := m.lock(ctx, conn)
		if lockErr != nil {
			return lockErr
		}
		// 解锁失败不影响迁移结果：unlock 内已记日志并丢弃持锁连接
		defer func() { _ = unlock() }()
		applied, err = m.apply(ctx, conn, target, sharedTx, migrations)
		return err
	})
	return applied, err
}

// apply 迁移主循环：建账本（幂等）、读已应用集，按入参顺序认领并执行尚未应用
// 的迁移，返回本次实际应用的迁移名。record 为账本所在的执行句柄（postgres 为
// Connection 固定的单连接，其它方言为 recordDB 本身）；target 为迁移本体执行的
// 目标连接；sharedTx 见 sharesTransaction。每条迁移按形态二选一：
//   - 先记后跑（常规）：记录事务内先写认领行再执行 Up——共享事务时同成败；
//     不共享时 Up 先行提交、认领行随后提交（见 Run）。
//   - 先跑后记（退化）：不共享事务且 target 池容不下两条连接时，预认领事务会
//     占着唯一连接把 Up 卡死——不预认领，Up 在 target 自己的事务里先行提交，
//     记录行随后写入；撞主键即另一执行者已应用并记录，按跳过处理、不计入
//     applied。并发执行者可能都跑一遍 Up：至少一次语义（宁可重跑，不可漏跑，
//     Up 须幂等）。
func (m *Migrator) apply(ctx context.Context, record, target *gorm.DB, sharedTx bool, migrations []registry.Migration) ([]string, error) {
	if err := ensureSchemaMigrations(ctx, record); err != nil {
		return nil, err
	}
	recorded, err := appliedSet(ctx, record)
	if err != nil {
		return nil, err
	}

	var applied []string
	for _, mig := range migrations {
		if recordedChecksum, ok := recorded[mig.Name]; ok {
			// checksum 校验：账本与代码两侧都非空且不等即报错——同一迁移名下内容
			// 已变（见 ErrMigrationChecksumMismatch）；任一侧为空视为兼容
			if recordedChecksum != "" && mig.Checksum != "" && recordedChecksum != mig.Checksum {
				return applied, fmt.Errorf("migration %s checksum mismatch: applied %q, code %q: %w",
					mig.Name, recordedChecksum, mig.Checksum, ErrMigrationChecksumMismatch)
			}
			continue
		}

		var (
			upErr          error
			appliedByOther bool
		)
		if !sharedTx && !poolAllows(target, 2) {
			// 退化：先跑后记——不预认领（见函数注释）
			upErr = m.up(ctx, target, mig)
			if upErr == nil {
				var claimed bool
				claimed, upErr = claimMigration(ctx, record, mig)
				appliedByOther = upErr == nil && !claimed
			}
		} else {
			upErr = record.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				// 先记后跑：记录行即执行权凭据。无咨询锁的方言上并发执行者都会
				// 读到「未应用」，靠这行写入先抢数据库写锁——后到者等前者提交后
				// 撞主键（影响 0 行）即跳过，Up 不重复执行。共享事务时 Up 失败
				// 则记录随之回滚；不共享时本事务随 Up 的错误回滚（记录同样不留痕）。
				claimed, err := claimMigration(ctx, tx, mig)
				if err != nil {
					return err
				}
				if !claimed {
					appliedByOther = true
					return nil
				}
				if sharedTx {
					return mig.Up(ctx, tx)
				}
				return m.up(ctx, target, mig)
			})
		}
		if upErr != nil {
			if errors.Is(upErr, ErrMigrationSkipped) {
				// 本次跳过：Up 所在事务已随哨兵回滚、记录行未写（应用记录不留痕），
				// 该迁移下次执行时重新参与判定
				m.log.InfoContext(ctx, "migration skipped", "name", mig.Name)
				continue
			}
			return applied, fmt.Errorf("migration %s failed: %w", mig.Name, upErr)
		}
		if appliedByOther {
			m.log.InfoContext(ctx, "migration skipped: applied by another runner", "name", mig.Name)
			continue
		}
		applied = append(applied, mig.Name)
		m.log.InfoContext(ctx, "migration applied", "name", mig.Name)
	}
	return applied, nil
}

// WithLock 在迁移咨询锁下执行 fn：postgres 在 recordDB 的固定单连接上取会话级
// 咨询锁（与 Run 同键——版本化迁移与无名基线闭包之间同样互斥，等待有上限），
// fn 返回后解锁；其它方言不加锁、不触库，直接执行 fn（sqlite 依赖文件锁）。
// fn 的错误原样返回。无名基线闭包（每次启动都执行的 AutoMigrate）经它在
// MigrateData 中与具名迁移串行化：api 与 worker 同时首启时不致在同一条
// CREATE TABLE 上竞争。postgres 上 fn 在持锁连接之外另取连接执行（fn 不接收
// 该连接）——recordDB 所在连接池的 max_open 须 ≥ 2；容不下时（单连接池）退化
// 为不加锁直跑（fn 取不到第二条连接会一直等到 ctx 结束，启动卡死；退化即引入
// 咨询锁之前的行为）并记告警。
func (m *Migrator) WithLock(ctx context.Context, fn func() error) error {
	if m.recordDB == nil {
		return errors.New("migrator record db is nil")
	}
	if fn == nil {
		return errors.New("migrator with lock fn is nil")
	}
	if !isPostgres(m.recordDB) {
		return fn()
	}
	if !poolAllows(m.recordDB, 2) {
		m.log.WarnContext(ctx, "migration record pool max_open=1, running without advisory lock (set max_open >= 2)")
		return fn()
	}
	return m.recordDB.WithContext(ctx).Connection(func(conn *gorm.DB) error {
		unlock, err := m.lock(ctx, conn)
		if err != nil {
			return err
		}
		defer func() { _ = unlock() }()
		return fn()
	})
}

// up 在 target 自己的事务里执行 Up 并提交（不共享事务的形态：跨库无共同事务，
// 或 mysql DDL 隐式提交，见 sharesTransaction）——认领行若已写在记录事务里，对
// 其提交前不可见。target 连接池容不下两条连接（max_open < 2）时记告警并提示把
// max_open 调到 >= 2：同库 mysql 形态下预认领事务正占着一条、Up 事务再取一条会
// 一直等到 ctx 结束——调用方在此情形不走预认领（先跑后记的退化路径，见 apply）；
// 跨库形态虽无此争用，为简化同样走该退化路径。共享事务形态不经此函数（Up 直接
// 跑在记录事务内，同事务成败）。
func (m *Migrator) up(ctx context.Context, target *gorm.DB, mig registry.Migration) error {
	if !poolAllows(target, 2) {
		m.log.WarnContext(ctx, "migration target pool max_open=1, running up before record (set max_open >= 2)",
			"name", mig.Name)
	}
	return target.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return mig.Up(ctx, tx)
	})
}

// claimMigration 写认领行（「先记后跑」的记）：主键撞名即另一执行者已认领或已
// 记录，影响行数为 0——返回 false，不报错。
func claimMigration(ctx context.Context, db *gorm.DB, mig registry.Migration) (bool, error) {
	claimed := db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).
		Create(&schemaMigration{Name: mig.Name, AppliedAt: time.Now(), Checksum: mig.Checksum})
	if claimed.Error != nil {
		return false, claimed.Error
	}
	return claimed.RowsAffected > 0, nil
}

// sharesTransaction 判定迁移的 Up 能否与其应用记录同事务。同库是必要条件
// （跨库无共同事务），此外方言的 DDL 必须事务化：
//   - postgres / sqlite：DDL 事务化，同库即同事务——记录与 Up 同成败（恰好一次）。
//   - mysql：DDL 隐式提交。同事务时记录行会被 Up 的首条建表语句永久提交，
//     此后 Up 失败即「已报失败却记为已应用、且不再重试」，故恒不共享事务
//     （同库亦然），走「Up 先行提交、记录随后提交」的至少一次路径。
//   - 其它方言：DDL 是否事务化未经核实，同样不共享（宁可重跑，不可漏跑）。
func sharesTransaction(dialector string, sameDatabase bool) bool {
	if !sameDatabase {
		return false
	}
	switch dialector {
	case "postgres", "sqlite":
		return true
	default:
		return false
	}
}

// samePool 两句柄是否共用同一连接池（同一 *sql.DB）：同池即同库，是 Up 可与
// 应用记录同事务的必要条件（另见 sharesTransaction）。派生句柄（WithContext/
// Session）与原句柄同池，按同库对待——否则记录事务持有的写锁会挡住另一连接
// 上的 Up（sqlite 上即 database is locked）。两个连接名指向同一库（不同池）
// 无法在此辨识，按跨库处理。
func samePool(a, b *gorm.DB) bool {
	if a == b {
		return true
	}
	aDB, aErr := a.DB()
	bDB, bErr := b.DB()
	return aErr == nil && bErr == nil && aDB == bDB
}

// isPostgres 连接是否为 postgres 方言（唯一配咨询锁的方言）。
func isPostgres(db *gorm.DB) bool {
	return dialectName(db) == "postgres"
}

// poolAllows 连接池能否同时容纳 n 条连接：max_open 为 0（不限）或 ≥ n 即可。
// 派生句柄按其底层 *sql.DB 判定；句柄为 nil 或取不到底层连接池按不容纳处理——
// 宁可多发一条告警、走退化路径，不可在单连接池上死等。
func poolAllows(db *gorm.DB, n int) bool {
	if db == nil {
		return false
	}
	sqlDB, err := db.DB()
	if err != nil || sqlDB == nil {
		return false
	}
	maxOpen := sqlDB.Stats().MaxOpenConnections
	return maxOpen == 0 || maxOpen >= n
}

// lock 取方言级互斥并返回解锁函数：postgres 在 conn（Connection 固定的单连接）
// 上取会话级咨询锁——有界等待，未取到时间隔 advisoryLockRetryInterval 重试，
// 累计超过等待上限返回 ErrMigrationLockWaitTimeout；其它方言不加锁（sqlite
// 依赖文件锁），解锁函数为空操作。
func (m *Migrator) lock(ctx context.Context, conn *gorm.DB) (unlock func() error, err error) {
	if !isPostgres(conn) {
		return func() error { return nil }, nil
	}
	if err := m.acquireAdvisoryLock(ctx, conn); err != nil {
		return nil, err
	}
	return func() error { return m.unlock(ctx, conn) }, nil
}

// acquireAdvisoryLock 轮询取会话级咨询锁（pg_try_advisory_lock 立即返回、不阻塞
// 会话）：未取到时按 lockWait 给出的时长等待后重试，直到取到、等待额度耗尽或
// 调用方 ctx 结束。
//
// 两键形态：键一为常量、键二为当前 schema 的哈希——同库不同 schema（测试隔离）
// 互不干扰，同 schema 的多进程互斥。current_schema() 可为 NULL（search_path 指向
// 不存在的 schema）：COALESCE 兜底取空串的哈希，否则 hashtext(NULL) 为 NULL、
// pg_try_advisory_lock 的 NULL 键使整句返回 NULL，Scan 进 bool 报错、锁永远取不到。
func (m *Migrator) acquireAdvisoryLock(ctx context.Context, conn *gorm.DB) error {
	start := time.Now()
	for {
		var acquired bool
		if err := conn.WithContext(ctx).Raw("SELECT pg_try_advisory_lock(?, hashtext(COALESCE(current_schema(), '')))", advisoryLockKey).Scan(&acquired).Error; err != nil {
			return fmt.Errorf("acquire migration advisory lock failed: %w", err)
		}
		if acquired {
			return nil
		}
		wait, err := lockWait(time.Since(start), m.lockWaitTimeout, ctx.Err())
		if err != nil {
			return fmt.Errorf("acquire migration advisory lock failed: %w", err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("acquire migration advisory lock failed: %w", ctx.Err())
		case <-time.After(wait):
		}
	}
}

// lockWait 一次未取到锁后的等待判定（纯函数）：返回距下一次重试应等待的时长
// （不超过剩余等待额度）；等待额度耗尽返回 ErrMigrationLockWaitTimeout，调用方
// ctx 已结束返回其 ctx 错误——取消与超时是两种成因，不得混为一谈。
func lockWait(elapsed, limit time.Duration, ctxErr error) (time.Duration, error) {
	if ctxErr != nil {
		return 0, ctxErr
	}
	remaining := limit - elapsed
	if remaining <= 0 {
		return 0, ErrMigrationLockWaitTimeout
	}
	if advisoryLockRetryInterval < remaining {
		return advisoryLockRetryInterval, nil
	}
	return remaining, nil
}

// unlock 释放 conn 上的会话级咨询锁，返回解锁结果（nil = 已释放；
// driver.ErrBadConn = 解锁未达成且连接已丢弃）。
//
// 解锁不随调用方 ctx 取消：迁移可能正因 ctx 取消/超时而中断，锁仍须释放——
// 连接归还连接池后会话锁不会消失，后到的执行者将被挡到等待上限。
// WithoutCancel 保留链路值（日志可关联），仅摘掉取消信号；另设显式超时上限
// （unlockTimeout）——网络黑洞上无上限的解锁会把启动/关闭流程一并挂死，超时
// 走与失败相同的丢弃路径。
//
// 解锁未达成有两种形态，处置相同——会话可能仍持锁，把该连接从连接池丢弃
// （discardConnection：底层连接关闭即会话结束，会话级锁随之释放），并记 Error
// 日志：
//   - 解锁语句报错；
//   - 语句成功却未释放任何锁（pg_advisory_unlock 返回 false）：会话当前并不持有
//     这把键的锁——两键形态的键二按解锁时的 schema 重算，迁移若在固定会话上持久化
//     了 SET search_path，键二已与加锁时不同，原锁仍挂在会话上。语句成功不等于
//     锁已释放，不得当成成功放行。
func (m *Migrator) unlock(ctx context.Context, conn *gorm.DB) error {
	// 解锁不计入取消（见上）：WithoutCancel 摘取消信号，超时上限独立兜底
	unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), m.unlockTimeout)
	defer cancel()
	// 两键形态与 acquireAdvisoryLock 同键（键二按同一会话的当前 schema 派生）
	var released bool
	if err := conn.WithContext(unlockCtx).Raw("SELECT pg_advisory_unlock(?, hashtext(COALESCE(current_schema(), '')))", advisoryLockKey).Scan(&released).Error; err != nil {
		m.log.ErrorContext(unlockCtx, "migration advisory unlock failed, discarding connection", "err", err)
		return discardConnection(conn)
	}
	if !released {
		m.log.ErrorContext(unlockCtx, "migration advisory unlock released nothing, discarding connection")
		return discardConnection(conn)
	}
	return nil
}

// discardConnection 让连接池丢弃 conn 当前固定的连接（conn 须是 gorm Connection
// 固定的单连接句柄）：经 *sql.Conn 的 Raw 返回 driver.ErrBadConn——database/sql
// 据此关闭底层连接而不是归还连接池。返回 driver.ErrBadConn；入参不是固定连接
// 句柄时无从丢弃，返回说明性错误。
func discardConnection(conn *gorm.DB) error {
	sqlConn, ok := conn.Statement.ConnPool.(*sql.Conn)
	if !ok {
		return errors.New("discard connection failed: not a dedicated connection")
	}
	// Raw 已被 database/sql 关闭的连接（ErrConnDone）同样算已丢弃
	_ = sqlConn.Raw(func(any) error { return driver.ErrBadConn })
	return driver.ErrBadConn
}

// ensureSchemaMigrations 建应用记录表（幂等）。
func ensureSchemaMigrations(ctx context.Context, conn *gorm.DB) error {
	if err := conn.WithContext(ctx).AutoMigrate(&schemaMigration{}); err != nil {
		// 无咨询锁的方言（sqlite）并发首启：双方同过存在性检查，后到者的
		// CREATE 报「已存在」。表尚不存在即真失败；已被并发执行者建好则重跑
		// 一次核对表结构（真缺漏在此报出，不被并发情形掩盖）。
		if !conn.Migrator().HasTable(&schemaMigration{}) {
			return fmt.Errorf("ensure schema_migrations failed: %w", err)
		}
		if err := conn.WithContext(ctx).AutoMigrate(&schemaMigration{}); err != nil {
			return fmt.Errorf("ensure schema_migrations failed: %w", err)
		}
	}
	return nil
}

// appliedSet 读已应用的迁移账本：迁移名 → 应用时记录的 checksum（引入该列之前
// 的旧记录为空串）。
func appliedSet(ctx context.Context, conn *gorm.DB) (map[string]string, error) {
	var rows []schemaMigration
	if err := conn.WithContext(ctx).Model(&schemaMigration{}).Select("name", "checksum").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("load applied migrations failed: %w", err)
	}
	recorded := make(map[string]string, len(rows))
	for _, row := range rows {
		recorded[row.Name] = row.Checksum
	}
	return recorded, nil
}
