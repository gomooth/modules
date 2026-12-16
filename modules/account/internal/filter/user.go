package filter

type User struct {
	Account     string
	AccountLike string
	Keyword     string
}

type UserLoginLog struct {
	UserID  uint
	UserIDs []uint
}
