package models

import (
	"encoding/json"
	"time"
)

type BackupPolicy struct {
	ID               uint                `gorm:"primaryKey" json:"id"`
	TenantID         uint                `gorm:"index;not null" json:"-"`
	HostID           uint                `gorm:"index;not null" json:"-"`
	HostUUID         string              `gorm:"size:64;not null" json:"host_uuid"`
	Name             string              `gorm:"size:128;not null" json:"name"`
	Platform         string              `gorm:"size:16;not null" json:"platform"`
	MaxAgeHours      int                 `gorm:"not null" json:"max_age_hours"`
	AlertEnabled     bool                `gorm:"not null" json:"alert_enabled"`
	NotifyInstanceID *uint               `json:"notify_instance_id"`
	ConfigVersion    uint                `gorm:"not null" json:"-"`
	LastStartedAt    *time.Time          `json:"-"`
	LastObservedAt   *time.Time          `json:"-"`
	LastCheckedAt    *time.Time          `json:"last_checked_at"`
	LastStatus       string              `gorm:"size:16" json:"last_status"`
	LastError        string              `gorm:"type:text" json:"last_error,omitempty"`
	LastCounts       *BackupHealthCounts `gorm:"serializer:json;type:text" json:"last_counts,omitempty"`
	CreatedAt        time.Time           `json:"created_at"`
	UpdatedAt        time.Time           `json:"updated_at"`
}

type BackupHealthCounts struct {
	Fresh   int `json:"fresh"`
	Stale   int `json:"stale"`
	Missing int `json:"missing"`
	Unknown int `json:"unknown"`
}

type BackupPolicyRun struct {
	ID        uint            `gorm:"primaryKey" json:"id"`
	TenantID  uint            `gorm:"not null;index:idx_backup_policy_history" json:"-"`
	PolicyID  uint            `gorm:"not null;index:idx_backup_policy_history" json:"policy_id"`
	CheckedAt time.Time       `gorm:"not null;index:idx_backup_policy_history,sort:desc" json:"checked_at"`
	Status    string          `gorm:"size:16;not null" json:"status"`
	Trigger   string          `gorm:"size:16" json:"trigger,omitempty"`
	Error     string          `gorm:"type:text" json:"error,omitempty"`
	Report    json.RawMessage `gorm:"serializer:json;type:text" json:"report,omitempty"`
}

type BackupRecoveryDrill struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	TenantID    uint      `gorm:"not null;index:idx_backup_drills" json:"-"`
	PolicyID    uint      `gorm:"not null;index:idx_backup_drills" json:"policy_id"`
	PerformedAt time.Time `gorm:"not null;index:idx_backup_drills,sort:desc" json:"performed_at"`
	Result      string    `gorm:"size:16;not null" json:"result"`
	Evidence    string    `gorm:"type:text;not null" json:"evidence"`
	CreatedBy   uint      `gorm:"not null" json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
}
