package model

import (
	"time"

	"gorm.io/gorm"
)

// OIDCProvider OIDC 身份源配置（表 oidc_providers，DDL 权威：迁移读同一份模型）。
// 一行一个身份源，name 的唯一索引为全量唯一索引：软删除后的同名身份源可以
// 重建——DAO 写入先清软删撞键行（三方言一致；条件部分索引 MySQL 不支持）；
// 索引名带表名（sqlite 索引名为库级全局）；
// 迁移禁建外键（default_role_id 仅存 id 软引用 roles.id）。
type OIDCProvider struct {
	ID uint `gorm:"primaryKey"`

	// Name 唯一标识名（字母/数字/-/_）
	Name string `gorm:"size:63;not null;uniqueIndex:uk_oidc_providers_name;comment:标识名"`
	// DisplayName 登录页按钮展示名
	DisplayName string `gorm:"size:64;not null;default:'';comment:展示名"`
	// IssuerURL 标准 OIDC Issuer URL（保留用户输入原样，仅去首尾空白，不剥离末尾斜杠）
	IssuerURL string `gorm:"size:255;not null;default:'';comment:Issuer地址"`
	// InternalURL 可选的后端内网访问地址（scheme://host[:port]；留空=与 IssuerURL 相同）
	InternalURL string `gorm:"size:255;not null;default:'';comment:内网地址"`
	// ClientID OAuth2 Client ID
	ClientID string `gorm:"size:128;not null;default:'';comment:客户端ID"`
	// ClientSecret 密文（经平台 secrets 加密落库；空串=未配置或 Public Client）
	ClientSecret string `gorm:"type:text;not null;default:'';comment:客户端密钥密文"`
	// Scopes 空格分隔的请求 scope（后端强制确保包含 openid）
	Scopes string `gorm:"size:255;not null;default:'openid profile email';comment:请求scope"`
	// RedirectURI 可选的固定回调地址（留空由前端按当前 Origin 拼 /auth/oidc/callback）
	RedirectURI string `gorm:"size:255;not null;default:'';comment:回调地址"`
	// Enabled 是否启用（仅启用项出现在登录页与可用绑定列表）
	Enabled bool `gorm:"not null;default:false;comment:是否启用"`
	// AutoCreateUser 首次登录未命中绑定时，是否自动创建本地用户（指针形态规避
	// gorm 对 default:true 零值 bool 在 INSERT 时跳过列并回读库默认的问题：
	// 显式传 &false 单次 INSERT 即落库 false，未指定 nil 才走库缺省 true）
	AutoCreateUser *bool `gorm:"not null;default:true;comment:自动建号"`
	// DefaultRoleID 自动建号时授予的默认角色 ID（软引用 roles.id，0=未配置）
	DefaultRoleID uint `gorm:"not null;default:0;comment:默认角色ID"`
	// AutoBindByAccount 未命中绑定时，是否允许按 AccountClaim 匹配本地 users.account 自动绑定
	AutoBindByAccount bool `gorm:"not null;default:false;comment:按账号自动绑定"`
	// AccountClaim 用于生成新账号名及可选匹配本地账号的 OIDC claim
	// （preferred_username / email / sub）
	AccountClaim string `gorm:"size:64;not null;default:'preferred_username';comment:账号claim"`
	// InsecureSkipVerify 后端访问自签证书 IdP 时是否跳过 TLS 校验
	InsecureSkipVerify bool `gorm:"not null;default:false;comment:跳过TLS校验"`
	// SortOrder 登录页展示顺序（升序，同序按 id ASC）
	SortOrder int `gorm:"not null;default:0;comment:展示顺序"`
	// Status 最近一次测试连接结果（""=未测试 / ok / error）
	Status string `gorm:"size:32;not null;default:'';comment:连接测试状态"`
	// Message 最近一次测试连接结果说明
	Message string `gorm:"type:text;not null;default:'';comment:连接测试说明"`
	// CheckedAt 最近一次测试连接时间（未测试为空）
	CheckedAt *time.Time `gorm:"comment:连接测试时间"`

	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

func (OIDCProvider) TableName() string {
	return "oidc_providers"
}

// ShouldAutoCreateUser 首次登录未命中绑定时是否自动建号（nil 按库缺省 true）。
func (p *OIDCProvider) ShouldAutoCreateUser() bool {
	return p.AutoCreateUser == nil || *p.AutoCreateUser
}
