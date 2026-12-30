package repository

import (
	"gorm.io/gorm"

	"dwz-admin/internal/model"
)

// NotificationChannelRepo persists global alert notification channels (v1.38).
type NotificationChannelRepo interface {
	List() ([]model.NotificationChannel, error)
	FindByID(id uint64) (*model.NotificationChannel, error)
	Create(channel *model.NotificationChannel) error
	Update(channel *model.NotificationChannel) error
	Delete(id uint64) error
}

type notificationChannelRepo struct {
	db *gorm.DB
}

func NewNotificationChannelRepo(db *gorm.DB) NotificationChannelRepo {
	return &notificationChannelRepo{db: db}
}

func (r *notificationChannelRepo) List() ([]model.NotificationChannel, error) {
	var rows []model.NotificationChannel
	if err := r.db.Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *notificationChannelRepo) FindByID(id uint64) (*model.NotificationChannel, error) {
	var row model.NotificationChannel
	if err := r.db.First(&row, id).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *notificationChannelRepo) Create(channel *model.NotificationChannel) error {
	return r.db.Create(channel).Error
}

func (r *notificationChannelRepo) Update(channel *model.NotificationChannel) error {
	// Explicit column list: ConfigEnc is a non-zero string and Enabled may be
	// false (zero value), which a plain Save/Updates(map) could skip.
	return r.db.Model(&model.NotificationChannel{}).
		Where("id = ?", channel.ID).
		Updates(map[string]interface{}{
			"name":       channel.Name,
			"type":       channel.Type,
			"enabled":    channel.Enabled,
			"config_enc": channel.ConfigEnc,
		}).Error
}

func (r *notificationChannelRepo) Delete(id uint64) error {
	return r.db.Delete(&model.NotificationChannel{}, id).Error
}
