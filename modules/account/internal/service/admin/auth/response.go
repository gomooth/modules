package auth

type TokenEntity struct {
	AccessToken string `json:"accessToken"`
	ExpireTime  int64  `json:"expire"`

	Profile *ProfileEntity `json:"profile,omitempty"`
}

type ProfileEntity struct {
	ID          uint     `json:"id"`
	Name        string   `json:"name"`
	AvatarURL   string   `json:"avatar"`
	CurrentRole string   `json:"currentRole"`
	Roles       []string `json:"roles"`
}
