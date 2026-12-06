package models

import "time"

// ProbeNotice records delivery to a single notifier. Backup notices retain their outcome.
// Channel credentials stay on the notifier instance.
type ProbeNotice struct {
	ID          uint      `gorm:"primaryKey;index:idx_pending_probe_notice,where:finished_at IS NULL"`
	TenantID    uint      `gorm:"not null"`
	ProbeID     uint      `gorm:"not null;index:idx_probe_notice_order"`
	InstanceID  uint      `gorm:"not null;index:idx_probe_notice_order"`
	Name        string    `gorm:"size:128;not null"`
	Recovered   bool      `gorm:"not null"`
	DownSince   time.Time `gorm:"not null"`
	ObservedAt  time.Time `gorm:"not null"`
	AvailableAt time.Time `gorm:"not null;index"`
	Attempts    int       `gorm:"not null;default:0"`

	BackupPolicyID uint `gorm:"not null;default:0;index:idx_backup_notice_order"`
	BackupVersion  uint
	BackupEventID  uint   `gorm:"index"`
	BackupMessage  string `gorm:"type:text"`
	ChannelName    string `gorm:"size:128"`
	DeliveryState  string `gorm:"size:16"`
	FinishedAt     *time.Time
}
