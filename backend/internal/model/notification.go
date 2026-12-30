package model

import "time"

// NotificationChannel is one outbound alert notification destination
// (v1.38). ConfigEnc holds the AES-256-GCM encrypted JSON config; it is never
// serialized or logged. Type is one of wecom / dingtalk / feishu / telegram /
// wxpusher / webhook.
type NotificationChannel struct {
	ID        uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	Name      string    `gorm:"size:64;not null" json:"name"`
	Type      string    `gorm:"size:32;not null;index:idx_notification_channels_type" json:"type"`
	Enabled   bool      `gorm:"not null" json:"enabled"`
	ConfigEnc string    `gorm:"column:config_enc;type:text;not null" json:"-"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (NotificationChannel) TableName() string { return "notification_channels" }
