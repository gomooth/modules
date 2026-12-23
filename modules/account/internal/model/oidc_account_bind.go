package model

import (
	"time"

	"gorm.io/gorm"
)

// OIDCAccountBind OIDC 账号绑定（表 oidc_account_binds，DDL 权威：迁移读同一份模型）。
// provider_id/user_id 仅存 id 软引用（迁移禁建外键）；两条全量唯一索引
// （索引名带表名——sqlite 索引名为库级全局）：软删后的绑定可重建，DAO 写入
// 先清软删撞键行（三方言一致；条件部分索引 MySQL 不支持）——
//   - uk_oidc_binds_provider_subject：同一身份源下同一外部 sub 只绑定一个本地用户，
//     解绑软删后可重新绑定；
//   - uk_oidc_binds_provider_user：同一本地用户在同一身份源下只绑定一个外部账号。
type OIDCAccountBind struct {
	ID uint `gorm:"primaryKey"`

	// ProviderID 身份源 ID（软引用 oidc_providers.id）
	ProviderID uint `gorm:"not null;uniqueIndex:uk_oidc_binds_provider_subject,priority:1;uniqueIndex:uk_oidc_binds_provider_user,priority:1;comment:身份源ID"`
	// UserID 本地用户 ID（软引用 users.id）
	UserID uint `gorm:"not null;index:idx_oidc_binds_user_id;uniqueIndex:uk_oidc_binds_provider_user,priority:2;comment:用户ID"`
	// Subject OIDC sub（同一 Issuer 下全局稳定唯一）；列宽 191 为 MySQL
	// utf8mb4 组合唯一索引前缀上限内的可移植宽度（255 撞 767 字节限制）
	Subject string `gorm:"size:191;not null;uniqueIndex:uk_oidc_binds_provider_subject,priority:2;comment:OIDC sub"`
	// Username 最近一次登录/绑定时 IdP 返回的 preferred_username 快照（展示用）
	Username string `gorm:"size:128;not null;default:'';comment:用户名快照"`
	// Email 最近一次登录/绑定时 IdP 返回的 email 快照（展示用）
	Email string `gorm:"size:255;not null;default:'';comment:邮箱快照"`
	// Nickname 最近一次登录/绑定时 IdP 返回的 name 快照（展示用）
	Nickname string `gorm:"size:128;not null;default:'';comment:昵称快照"`
	// BindAt 绑定建立时间
	BindAt time.Time `gorm:"not null;default:current_timestamp;comment:绑定时间"`
	// LastLoginAt 最近一次经该绑定登录的时间（从未登录为空）
	LastLoginAt *time.Time `gorm:"comment:最近登录时间"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

func (OIDCAccountBind) TableName() string {
	return "oidc_account_binds"
}
