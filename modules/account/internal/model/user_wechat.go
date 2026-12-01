package model

import (
	"time"

	"gorm.io/gorm"
)

type UserWechat struct {
	ID        uint           `gorm:"primaryKey"`
	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`

	UserID uint `gorm:"not null;index"`
	BindAt *time.Time

	AppID      string `gorm:"size:32"`
	OpenID     string `gorm:"size:64;uniqueIndex"`
	UnionID    string
	Nickname   string
	Gender     uint
	Province   string
	City       string
	Country    string
	HeadImgURL string
	Privilege  string

	PhoneNumber      string
	PurePhoneNumber  string
	PhoneCountryCode string
}
