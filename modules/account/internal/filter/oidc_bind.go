package filter

// OIDCProvider OIDC 身份源列表过滤器（零值表示"不筛选"）。
type OIDCProvider struct {
	ID      uint
	IDs     []uint
	Name    string
	Enabled *bool
}

// OIDCBind OIDC 账号绑定列表过滤器（零值表示"不筛选"）。
type OIDCBind struct {
	ID         uint
	IDs        []uint
	ProviderID uint
	UserID     uint
	UserIDs    []uint
	// Keyword 关键词：匹配本地用户 account / nickname 的包含（命中列在
	// users 表，DAO 层以 EXISTS 子查询实现）
	Keyword string
}
