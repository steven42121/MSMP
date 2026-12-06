package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/services"

	"gorm.io/gorm"
)

var errBackupPolicyChanged = errors.New("备份策略已更新或删除，请刷新后重试")

func runBackupPolicy(ctx context.Context, policy models.BackupPolicy, started time.Time, scheduled bool) (models.BackupPolicyRun, services.BackupProbeReport) {
	run := models.BackupPolicyRun{
		TenantID: policy.TenantID, PolicyID: policy.ID, CheckedAt: started, Status: "error", Trigger: "manual",
	}
	if scheduled {
		run.Trigger = "scheduled"
	}
	report, err := readBackupEvidence(ctx, policy.TenantID, policy.HostID, policy.Platform, policy.MaxAgeHours)
	if err != nil {
		run.Error = err.Error()
		return run, report
	}
	run.Report, err = json.Marshal(report)
	if err != nil {
		run.Error = "无法序列化备份证据"
		return run, report
	}
	run.Status, run.CheckedAt = "success", report.CheckedAt
	return run, report
}

func backupHealthCounts(report services.BackupProbeReport) models.BackupHealthCounts {
	var counts models.BackupHealthCounts
	for _, item := range report.Items {
		switch item.Status {
		case "fresh":
			counts.Fresh++
		case "stale":
			counts.Stale++
		case "missing":
			counts.Missing++
		default:
			counts.Unknown++
		}
	}
	return counts
}

// The policy row serializes completions across multiple schedules. A report
// can be saved as history even when a more recent run finished before it.
func recordBackupPolicyRun(tx *gorm.DB, snapshot models.BackupPolicy, run *models.BackupPolicyRun,
	report services.BackupProbeReport, counts models.BackupHealthCounts, started time.Time, scheduled bool) error {
	policy, err := loadBackupPolicy(tx, snapshot.TenantID, snapshot.ID, true)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && policy.ConfigVersion != snapshot.ConfigVersion) {
		return errBackupPolicyChanged
	}
	if err != nil {
		return err
	}
	if err := tx.Create(run).Error; err != nil {
		return err
	}
	history := tx.Model(&models.BackupPolicyRun{}).Where("tenant_id = ? AND policy_id = ?", policy.TenantID, policy.ID)
	recent := history.Session(&gorm.Session{}).Select("id").Order("checked_at DESC, id DESC").Limit(backupHistoryLimit)
	if err := history.Where("id NOT IN (?)", recent).Delete(&models.BackupPolicyRun{}).Error; err != nil {
		return err
	}

	evaluate := scheduled && run.Status == "success" &&
		(policy.LastObservedAt == nil || started.After(*policy.LastObservedAt))
	updates := map[string]any{}
	if policy.LastStartedAt == nil || started.After(*policy.LastStartedAt) {
		updates["last_started_at"], updates["last_checked_at"] = started, run.CheckedAt
		updates["last_status"], updates["last_error"] = run.Status, run.Error
		updates["last_counts"] = nil
		if run.Status == "success" {
			countsJSON, err := json.Marshal(counts)
			if err != nil {
				return err
			}
			updates["last_counts"] = string(countsJSON)
		}
	}
	if evaluate {
		updates["last_observed_at"] = started
	}
	if len(updates) > 0 {
		if err := tx.Model(&policy).UpdateColumns(updates).Error; err != nil {
			return err
		}
	}
	if evaluate {
		return enqueueBackupEvents(tx, policy, report)
	}
	return nil
}

func backupCronOutcome(ctx context.Context, job *models.CronJob, started time.Time, scheduled bool) cronOutcome {
	policy, err := loadBackupPolicy(db.DB.WithContext(ctx), job.TenantID, job.TargetID, false)
	if err != nil {
		const reason = "无法读取备份策略"
		return cronOutcome{status: "failed", reason: reason, summary: reason}
	}
	run, report := runBackupPolicy(ctx, policy, started, scheduled)
	counts := backupHealthCounts(report)
	outcome := cronOutcome{
		status: "success",
		summary: fmt.Sprintf("备份证据已更新，时限内 %d，超时 %d，缺失 %d，无法确认 %d",
			counts.Fresh, counts.Stale, counts.Missing, counts.Unknown),
	}
	if run.Status == "error" {
		outcome.status, outcome.reason, outcome.summary = "failed", run.Error, run.Error
	}
	outcome.record = func(tx *gorm.DB) error {
		return recordBackupPolicyRun(tx, policy, &run, report, counts, started, scheduled)
	}
	return outcome
}
