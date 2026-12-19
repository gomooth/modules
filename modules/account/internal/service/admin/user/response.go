package user

import (
	httmodel "github.com/gomooth/pkg/http/httpmodel"
)

type Entity struct {
	httmodel.ResponseModel `tstype:"-,extends"`

	CheckedGenre  uint8  `json:"checkedGenre"`
	Account       string `json:"account"`
	Email         string `json:"email"`
	Nickname      string `json:"nickname"`
	Gender        uint8  `json:"gender"`
	GenderText    string `json:"genderText"`
	AvatarURL     string `json:"avatarUrl"`
	HasPassword   bool   `json:"hasPassword"`
	State         int8   `json:"state"`
	StateText     string `json:"stateText"`
	LastLoginTime string `json:"lastLoginTime"`
	LastLoginIP   string `json:"lastLoginIp"`
	LastDriverNo  string `json:"lastDriverNo"`
	Genres        []int8 `json:"genres"`
}
