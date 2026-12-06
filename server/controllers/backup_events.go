package controllers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/plugins"
	"MSMP/server/services"

	"gorm.io/gorm"
)

// Called under the policy lock in the transaction storing a scheduled report.
// An unresolved guest remains unconfirmed when a scan loses sight of it.
func enqueueBackupEvents(tx *gorm.DB, policy models.BackupPolicy, report services.BackupProbeReport) error {
	var event models.HostEvent
	err := tx.Where("tenant_id = ? AND backup_policy_id = ? AND backup_version = ? AND resolved_at IS NULL",
		policy.TenantID, policy.ID, policy.ConfigVersion).Order("id DESC").First(&event).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	var previous []string
	if event.ID != 0 {
		if err := json.Unmarshal([]byte(event.BackupGuests), &previous); err != nil {
			return err
		}
	}
	unconfirmed := make(map[string]bool, len(previous))
	for _, id := range previous {
		unconfirmed[id] = true
	}
	newIssues := 0
	for _, item := range report.Items {
		switch item.Status {
		case "fresh":
			delete(unconfirmed, item.ID)
		case "missing", "stale":
			unconfirmed[item.ID] = true
			newIssues++
		}
	}
	if len(unconfirmed) == 0 {
		if event.ID == 0 {
			return nil
		}
		if err := tx.Model(&event).Update("resolved_at", report.CheckedAt).Error; err != nil {
			return err
		}
		return queueBackupTransition(tx, policy, event, report.CheckedAt, true)
	}
	ids := make([]string, 0, len(unconfirmed))
	for id := range unconfirmed {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	guestIDs, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	message := fmt.Sprintf("备份策略「%s」：%d 个对象超出 %d 小时或未发现备份", policy.Name, newIssues, policy.MaxAgeHours)
	if unverified := len(ids) - newIssues; unverified > 0 {
		message += fmt.Sprintf("，%d 个既有异常尚无法确认恢复", unverified)
	}
	if event.ID != 0 {
		return tx.Model(&event).Updates(map[string]any{"message": message, "backup_guests": string(guestIDs)}).Error
	}
	event = models.HostEvent{
		TenantID: policy.TenantID, HostID: policy.HostID, Type: "backup", Level: "warning",
		Message: message, BackupPolicyID: &policy.ID, BackupVersion: policy.ConfigVersion,
		BackupGuests: string(guestIDs), CreatedAt: report.CheckedAt,
	}
	if err := tx.Create(&event).Error; err != nil {
		return err
	}
	return queueBackupTransition(tx, policy, event, report.CheckedAt, false)
}

func queueBackupTransition(tx *gorm.DB, policy models.BackupPolicy, event models.HostEvent, observed time.Time, recovered bool) error {
	if !policy.AlertEnabled {
		return nil
	}
	query := tx.Model(&models.PluginInstance{}).
		Where("tenant_id = ? AND enabled = ? AND type = ?", policy.TenantID, true, plugins.PluginTypeNotifier)
	if policy.NotifyInstanceID != nil {
		query = query.Where("id = ?", *policy.NotifyInstanceID)
	}
	var channels []models.PluginInstance
	if err := query.Select("id", "name").Find(&channels).Error; err != nil {
		return err
	}
	if len(channels) == 0 {
		return nil
	}
	message := event.Message
	if recovered {
		message = fmt.Sprintf("备份策略「%s」涉及的异常对象均已读取到时限内的备份证据。从首次告警到恢复用时 %s。",
			policy.Name, observed.Sub(event.CreatedAt).Round(time.Second))
	}
	now := time.Now().UTC()
	notices := make([]models.ProbeNotice, 0, len(channels))
	for _, channel := range channels {
		notices = append(notices, models.ProbeNotice{
			TenantID: policy.TenantID, BackupPolicyID: policy.ID, BackupVersion: policy.ConfigVersion,
			BackupEventID: event.ID, InstanceID: channel.ID, ChannelName: channel.Name, BackupMessage: message,
			Name: policy.Name, ObservedAt: observed, DownSince: event.CreatedAt, AvailableAt: now, Recovered: recovered,
		})
	}
	return tx.CreateInBatches(&notices, 50).Error
}

func writeBackupDeliveries(w http.ResponseWriter, r *http.Request, event models.HostEvent) {
	type delivery struct {
		ID          uint       `json:"id"`
		ChannelName string     `json:"channel_name"`
		Recovered   bool       `json:"recovered"`
		Attempts    int        `json:"attempts"`
		State       string     `json:"state"`
		FinishedAt  *time.Time `json:"finished_at"`
	}
	rows := make([]delivery, 0)
	err := db.DB.WithContext(r.Context()).Model(&models.ProbeNotice{}).
		Select("id, channel_name, recovered, attempts, COALESCE(NULLIF(delivery_state, ''), 'pending') AS state, finished_at").
		Where("tenant_id = ? AND backup_event_id = ?", event.TenantID, event.ID).
		Order("id").Scan(&rows).Error
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取投递记录"})
		return
	}
	writeJSON(w, http.StatusOK, rows)
}
