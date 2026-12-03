package auth

type TokenEntity struct {
	AccessToken   string `json:"accessToken"`
	ExpireTime    int64  `json:"expire"`
	RefreshToken  string `json:"refreshToken,omitempty"`  // 无状态形态：一次性轮换的刷新凭证
	RefreshExpire int64  `json:"refreshExpire,omitempty"` // 无状态形态：refresh 寿命（秒）

	Profile *ProfileEntity `json:"profile,omitempty"`
}

type ProfileEntity struct {
	ID          uint     `json:"id"`
	Name        string   `json:"name"`
	AvatarURL   string   `json:"avatar"`
	CurrentRole string   `json:"currentRole"`
	Roles       []string `json:"roles"`
}
