package model

import (
	"time"

	"gorm.io/gorm"

	"server-api/modules/account/internal/attr"
)

type UserStat struct {
	ID        uint           `gorm:"primaryKey"`
	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`

	UserID         uint                  `gorm:"not null;uniqueIndex"`
	InviterID      uint                  `gorm:"not null;comment:邀请者ID"`
	FromGenre      uint                  `gorm:"not null;comment:来源方式：0-自然流量"`
	FromPlatformID attr.UserFromPlatform `gorm:"not null;comment:来源平台ID"`
	FromChannelID  uint                  `gorm:"not null;comment:来源渠道ID"`
	UTMSource      string                `gorm:"column:utm_source;size:256;comment:注册时广告投放来源"`
	UTMMedium      string                `gorm:"column:utm_medium;size:256;comment:注册时广告投放媒介"`
	UTMCampaign    string                `gorm:"column:utm_campaign;size:256;comment:注册时广告投放名称"`
	UTMTerm        string                `gorm:"column:utm_term;size:256;comment:注册时广告投放字词关键字"`
	UTMContent     string                `gorm:"column:utm_content;size:256;comment:注册时广告投放内容"`
	LastVisitAt    *time.Time
}
