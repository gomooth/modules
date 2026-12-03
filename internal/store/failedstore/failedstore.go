// Package failedstore 失败任务/失败消费记录的落库设施（平台层职责）。
//
// 设计要点（对应 shared 层纯度要求）：
//   - gorm 模型不导出：持久化技术封死在本包，不向任何上层泄漏类型
//   - 收 *gorm.DB 参数而非自取连接：避免「本包 → global → database →
//     database/internal（迁移）→ 本包」的 import 环
//   - 迁移与写入共用同一份模型定义（MigrateModels），消除双份定义漂移
//   - 未来失败记录若成为管理功能（查询/补偿），模块可直接 import 本包读取
package failedstore

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/gomooth/xerror"
	"gorm.io/gorm"
)

// JobFailure 定时任务失败记录（纯数据，无持久化依赖）。
type JobFailure struct {
	Name    string // 任务名
	Args    string // 参数（JSON）
	Payload string // 错误载荷（JSON）
	Errors  string // 错误堆栈
}

// ListenerFailure 消息消费失败记录（纯数据，无持久化依赖）。
type ListenerFailure struct {
	Engine  string // 来源引擎
	Group   string // consumer group
	Topic   string // 主题
	Msg     string // 原始消息
	Payload string // 错误载荷（JSON）
	Reason  string // 错误堆栈
}

// failedJob / failedListener gorm 模型（不导出：表 failed_jobs / failed_listeners）。
type failedJob struct {
	ID uint `gorm:"primaryKey"`

	JobName     string
	JobArgs     string `gorm:"type:text"`
	Payload     string `gorm:"type:text"`
	Errors      string `gorm:"type:text"`
	Handled     bool
	HandledAt   *int64
	Compensated bool

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

type failedListener struct {
	gorm.Model

	Engine        string
	ConsumeGroup  string
	Topic         string
	Msg           string `gorm:"type:text"`
	FailedPayload string `gorm:"type:text"`
	FailedReason  string `gorm:"type:text"`
	Handled       bool
	HandledAt     *int64
	Compensated   bool
}

// MigrateModels 返回迁移注册用的模型（供 internal/database 的 AutoMigrate）。
func MigrateModels() []any {
	return []any{&failedJob{}, &failedListener{}}
}

// MigrateTables 返回「模型 → 表说明」对（供迁移表注释注册）。
func MigrateTables() map[any]string {
	return map[any]string{
		&failedJob{}:      "失败系统任务记录",
		&failedListener{}: "失败消息消费记录",
	}
}

// SaveJobFailure 写入失败任务记录。
func SaveJobFailure(ctx context.Context, db *gorm.DB, in JobFailure) error {
	if db == nil {
		return nil
	}
	return db.WithContext(ctx).Create(&failedJob{
		JobName: in.Name,
		JobArgs: in.Args,
		Payload: in.Payload,
		Errors:  in.Errors,
	}).Error
}

// ErrDBNil 数据库连接句柄为空时返回。
var ErrDBNil = errors.New("failedstore: db is nil")

// SaveListenerFailure 写入失败消费记录。
func SaveListenerFailure(ctx context.Context, db *gorm.DB, in ListenerFailure) error {
	return saveListener(ctx, db, in, false)
}

// SaveListenerFailureCompensated 写入已补偿的消费失败留痕记录（置 handled/compensated/handled_at，
// 不出现在未处理失败列表中）。
func SaveListenerFailureCompensated(ctx context.Context, db *gorm.DB, in ListenerFailure) error {
	return saveListener(ctx, db, in, true)
}

func saveListener(ctx context.Context, db *gorm.DB, in ListenerFailure, compensated bool) error {
	if db == nil {
		return ErrDBNil
	}
	row := failedListener{
		Engine:        in.Engine,
		ConsumeGroup:  in.Group,
		Topic:         in.Topic,
		Msg:           in.Msg,
		FailedPayload: in.Payload,
		FailedReason:  in.Reason,
	}
	if compensated {
		now := time.Now().Unix()
		row.Handled = true
		row.HandledAt = &now
		row.Compensated = true
	}
	return db.WithContext(ctx).Create(&row).Error
}

// FailureRecord 失败记录查询行（list 命令输出面；jobs/listeners 共用，
// listener 行的 Group 有值、job 行的 Name 有值）。
type FailureRecord struct {
	ID     uint64
	Name   string // job 行
	Engine string // listener 行
	// listener 行；列名经 tag 映射，不把它别名为保留字 `group`——
	// 反引号是 MySQL 专属的标识符引用，PostgreSQL 上即语法错。
	Group       string `gorm:"column:consume_group"`
	Topic       string
	Msg         string
	Reason      string
	Handled     bool
	Compensated bool
}

// ListFailures 分页列出未 Handled 的失败记录（target ∈ jobs/listeners）。
func ListFailures(ctx context.Context, db *gorm.DB, target string, offset, limit int) ([]FailureRecord, int64, error) {
	if db == nil {
		return nil, 0, nil
	}
	var table, selectCols string
	switch target {
	case "jobs":
		table = "failed_jobs"
		selectCols = "id, job_name AS name, job_args AS msg, errors AS reason, handled, compensated"
	case "listeners":
		table = "failed_listeners"
		selectCols = "id, engine, consume_group, topic, msg, failed_reason AS reason, handled, compensated"
	default:
		return nil, 0, xerror.Errorf("failedstore: unknown target %q", target)
	}

	var total int64
	if err := db.WithContext(ctx).Table(table).Where("handled = ?", false).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	rows := make([]FailureRecord, 0, limit)
	err := db.WithContext(ctx).Table(table).Where("handled = ?", false).
		Order("id DESC").Offset(offset).Limit(limit).
		Select(selectCols).
		Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// MarkListenerHandled 标记 listener 失败记录已处理（compensated=true 记补偿态）。
func MarkListenerHandled(ctx context.Context, db *gorm.DB, id uint64, compensated bool) error {
	if db == nil {
		return nil
	}
	now := time.Now().Unix()
	return db.WithContext(ctx).Model(&failedListener{}).Where("id = ?", id).
		Updates(map[string]any{
			"handled":     true,
			"handled_at":  &now,
			"compensated": compensated,
		}).Error
}

// MarkJobHandled 标记 job 失败记录已处理（compensated=true 记补偿态）——
// 形态对齐 listener 侧（id 不存在时 RowsAffected 0 静默幂等）。
func MarkJobHandled(ctx context.Context, db *gorm.DB, id uint64, compensated bool) error {
	if db == nil {
		return nil
	}
	now := time.Now().Unix()
	return db.WithContext(ctx).Model(&failedJob{}).Where("id = ?", id).
		Updates(map[string]any{
			"handled":     true,
			"handled_at":  &now,
			"compensated": compensated,
		}).Error
}

// GetListenerFailure replay 按 id 取原始失败记录（不存在返回 nil, nil）。
func GetListenerFailure(ctx context.Context, db *gorm.DB, id uint64) (*ListenerFailure, error) {
	if db == nil {
		return nil, nil
	}
	var row failedListener
	err := db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &ListenerFailure{
		Engine:  row.Engine,
		Group:   row.ConsumeGroup,
		Topic:   row.Topic,
		Msg:     row.Msg,
		Payload: row.FailedPayload,
		Reason:  row.FailedReason,
	}, nil
}

// FailureReason 将错误格式化为失败记录的原因列文本：可读原因在前（命中超时/取消时
// 分别加「超时：」「取消：」前缀，XError 取不含错误码的 ChainMessage），调用栈在后
// （存在则换行追加）；err 为 nil 时返回空串。
func FailureReason(err error) string {
	if err == nil {
		return ""
	}

	msg := err.Error()
	if xe, ok := xerror.AsXError(err); ok {
		if cm := xe.ChainMessage(); cm != "" {
			msg = cm
		}
	}

	switch {
	case errors.Is(err, context.DeadlineExceeded):
		msg = "超时：" + msg
	case errors.Is(err, context.Canceled):
		msg = "取消：" + msg
	}

	if stack := strings.TrimSpace(xerror.StackTrace(err)); stack != "" {
		return msg + "\n" + stack
	}
	return msg
}
