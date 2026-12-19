package model

import "time"

// EmailDelivery is one outbound mail record. Pending/sending rows keep Body so
// the background worker can retry; terminal rows (sent/failed) clear it so
// verification/password-reset links are not retained in the database.
type EmailDelivery struct {
	ID            uint64     `gorm:"primaryKey;autoIncrement" json:"id"`
	Kind          string     `gorm:"size:32;not null" json:"kind"`
	Recipient     string     `gorm:"size:255;not null" json:"-"`
	Subject       string     `gorm:"size:255;not null" json:"subject"`
	Body          string     `gorm:"type:mediumtext" json:"-"`
	Status        string     `gorm:"size:16;not null" json:"status"`
	Attempts      int        `gorm:"not null" json:"attempts"`
	MaxAttempts   int        `gorm:"not null" json:"-"`
	LastError     string     `gorm:"size:512;not null" json:"last_error,omitempty"`
	NextAttemptAt *time.Time `json:"next_attempt_at,omitempty"`
	SentAt        *time.Time `json:"sent_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

func (EmailDelivery) TableName() string { return "email_deliveries" }
