package model

import (
	"time"

	"gorm.io/gorm"

	"server-api/modules/account/internal/attr"
)

type OpenAPP struct {
	ID        uint           `gorm:"primaryKey"`
	CreatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	UpdatedAt time.Time      `gorm:"not null;default:current_timestamp"`
	DeletedAt gorm.DeletedAt `gorm:"index"`

	AppID        string            `gorm:"not null;size:32;uniqueIndex"`
	AppSecret    string            `gorm:"not null;size:128;comment:密钥"`
	State        attr.OpenAPPState `gorm:"not null;default:0;comment:状态"`
	PushURL      string            `gorm:"not null;size:256;default:'';comment:数据接收地址"`
	PushQPSLimit uint              `gorm:"column:push_qps_limit;not null;default:0;comment:每秒QPS限制：0-不限制"`
}

func (OpenAPP) TableName() string {
	return "open_apps"
}
