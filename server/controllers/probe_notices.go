package controllers

import (
	"context"
	"fmt"
	"log"
	"time"

	"MSMP/server/models"
	"MSMP/server/plugins"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Called after the claimed cron job has been updated inside its transaction.
// PostgreSQL locks this probe as separate jobs/nodes can observe the same target.
// On SQLite the cron update has already acquired the transaction's writer lock.
func recordProbeObservation(tx *gorm.DB, tenantID, probeID uint, observed time.Time, up bool) error {
	var probe models.AvailProbe
	read := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND tenant_id = ? AND enabled = ? AND alert_enabled = ?", probeID, tenantID, true, true).
		Limit(1).Find(&probe)
	if read.Error != nil || read.RowsAffected == 0 {
		return read.Error
	}
	if (probe.AlertObservedAt != nil && !observed.After(*probe.AlertObservedAt)) ||
		(probe.AlertChangedAt != nil && !observed.After(*probe.AlertChangedAt)) {
		return nil
	}

	failures, since := probe.AlertFailures, probe.AlertDownSince
	if since == nil {
		since = &observed
	}
	notify := (up && failures == 2) || (!up && failures == 1)
	updates := map[string]any{"alert_observed_at": observed}
	if up {
		updates["alert_failures"] = 0
		updates["alert_down_since"] = nil
	} else {
		updates["alert_failures"] = min(failures+1, 2)
		updates["alert_down_since"] = *since
	}
	if err := tx.Model(&probe).UpdateColumns(updates).Error; err != nil {
		return err
	}
	if !notify {
		return nil
	}

	var instanceIDs []uint
	if err := tx.Model(&models.PluginInstance{}).
		Where("tenant_id = ? AND enabled = ? AND type = ?", tenantID, true, plugins.PluginTypeNotifier).
		Pluck("id", &instanceIDs).Error; err != nil {
		return err
	}
	now := time.Now().UTC()
	notices := make([]models.ProbeNotice, 0, len(instanceIDs))
	for _, id := range instanceIDs {
		notices = append(notices, models.ProbeNotice{
			TenantID: tenantID, ProbeID: probe.ID, InstanceID: id, Name: probe.Name,
			DownSince: *since, ObservedAt: observed, AvailableAt: now, Recovered: up,
		})
	}
	if len(notices) == 0 {
		return nil
	}
	return tx.CreateInBatches(&notices, 50).Error
}

func probeNotification(n models.ProbeNotice) plugins.Notification {
	if n.BackupPolicyID != 0 {
		title, level := "备份异常", "warning"
		if n.Recovered {
			title, level = "备份恢复", "info"
		}
		return plugins.Notification{Title: title, Level: level, Time: n.ObservedAt.Format(time.RFC3339), Message: n.BackupMessage}
	}
	notice := plugins.Notification{
		Title: "可用性探测故障", Level: "critical", Time: n.ObservedAt.Format(time.RFC3339),
		Message: fmt.Sprintf("探测「%s」已连续两次失败。", n.Name),
	}
	if n.Recovered {
		duration := n.ObservedAt.Sub(n.DownSince).Round(time.Second)
		notice.Title, notice.Level = "可用性探测恢复", "info"
		notice.Message = fmt.Sprintf("探测「%s」已恢复，从首次失败到恢复用时 %s。", n.Name, duration)
	}
	return notice
}

// Each pending row represents a single channel, so one channel's failure
// doesn't repeat a successful delivery to a different channel.
func RunProbeNotificationSender(ctx context.Context, database *gorm.DB) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		more, err := processNextProbeNotice(ctx, database)
		if err != nil && ctx.Err() == nil {
			log.Printf("[probe] notification queue: %v", err)
		}
		if more && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func processNextProbeNotice(ctx context.Context, database *gorm.DB) (bool, error) {
	conn := database.WithContext(ctx)
	now := time.Now().UTC()
	var notice models.ProbeNotice
	// Preserve incident/recovery delivery order even across multiple senders.
	result := conn.Where("finished_at IS NULL AND available_at <= ?", now).
		Where(`NOT EXISTS (SELECT 1 FROM probe_notices earlier WHERE earlier.probe_id = probe_notices.probe_id
			AND earlier.backup_policy_id = probe_notices.backup_policy_id
			AND earlier.instance_id = probe_notices.instance_id AND earlier.finished_at IS NULL AND earlier.id < probe_notices.id)`).
		Order("id ASC").Limit(1).Find(&notice)
	if result.Error != nil || result.RowsAffected == 0 {
		return false, result.Error
	}
	notice.Attempts++
	row := func() *gorm.DB { return conn.Model(&models.ProbeNotice{}).Where("id = ?", notice.ID) }
	claimed := row().Where("finished_at IS NULL AND attempts = ? AND available_at <= ?", notice.Attempts-1, now).
		UpdateColumns(map[string]any{"attempts": notice.Attempts, "available_at": now.Add(time.Minute)})
	if claimed.Error != nil || claimed.RowsAffected == 0 {
		return false, claimed.Error
	}

	// Recheck opt-in and channel enablement at send time. A reconfigured
	// probe cannot deliver queued notifications about its former target.
	var inst models.PluginInstance
	channel := conn.Where("tenant_id = ? AND id = ? AND type = ? AND enabled = ?",
		notice.TenantID, notice.InstanceID, plugins.PluginTypeNotifier, true)
	if notice.BackupPolicyID == 0 {
		channel = channel.Where(`EXISTS (SELECT 1 FROM avail_probes WHERE id = ? AND tenant_id = ?
			AND enabled = ? AND alert_enabled = ? AND (alert_changed_at IS NULL OR alert_changed_at < ?))`,
			notice.ProbeID, notice.TenantID, true, true, notice.ObservedAt)
	} else {
		policy := conn.Model(&models.BackupPolicy{}).Select("1").
			Where("id = ? AND tenant_id = ? AND config_version = ? AND alert_enabled = ?",
				notice.BackupPolicyID, notice.TenantID, notice.BackupVersion, true).
			Where("(notify_instance_id IS NULL OR notify_instance_id = ?)", notice.InstanceID)
		channel = channel.Where("EXISTS (?)", policy)
	}
	result = channel.Find(&inst)
	if result.Error != nil {
		return false, result.Error
	}
	claimedRow := row().Where("attempts = ?", notice.Attempts)
	status := "skipped"
	if result.RowsAffected > 0 {
		status = "sent"
		sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := sendNotifierInstance(sendCtx, inst, probeNotification(notice))
		cancel()
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err != nil {
			// Provider errors can include webhook credentials or response bodies.
			log.Printf("[notification] delivery %d to channel %d failed on attempt %d", notice.ID, inst.ID, notice.Attempts)
			status = "failed"
			if notice.Attempts < 3 {
				retry := time.Now().UTC().Add(time.Duration(notice.Attempts) * 30 * time.Second)
				return true, claimedRow.UpdateColumn("available_at", retry).Error
			}
		}
	}
	if notice.BackupPolicyID != 0 {
		return true, claimedRow.UpdateColumns(map[string]any{"finished_at": time.Now().UTC(), "delivery_state": status}).Error
	}
	return true, claimedRow.Delete(&models.ProbeNotice{}).Error
}
