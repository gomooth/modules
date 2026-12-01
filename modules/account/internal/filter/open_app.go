package filter

import "server-api/modules/account/internal/attr"

type OpenAPP struct {
	ID    uint
	IDs   []uint
	AppID string
	State *attr.OpenAPPState
}
