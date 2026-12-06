package controllers

import (
	"time"

	"MSMP/server/models"

	"gorm.io/gorm"
)

const backupScheduleGrace = 2 * time.Minute

type backupScheduleSummary struct {
	Status      string     `json:"status"`
	JobID       uint       `json:"job_id,omitempty"`
	JobName     string     `json:"job_name,omitempty"`
	Jobs        int        `json:"jobs"`
	EnabledJobs int        `json:"enabled_jobs"`
	NextRunAt   *time.Time `json:"next_run_at,omitempty"`
	LastDueAt   *time.Time `json:"last_due_at,omitempty"`
	Error       string     `json:"error,omitempty"`
}

type backupPolicyView struct {
	models.BackupPolicy
	Schedule  backupScheduleSummary `json:"schedule"`
	LastDrill *backupDrillSummary   `json:"last_drill,omitempty"`
}

func backupScheduleState(job models.CronJob, now time.Time) (string, int) {
	switch {
	case !job.Enabled:
		return "paused", 1
	case job.ScheduledStatus == "running":
		if job.ScheduledLeaseUntil != nil && job.ScheduledLeaseUntil.After(now) {
			return "running", 5
		}
		return "interrupted", 8
	case job.NextRunAt != nil && !job.NextRunAt.IsZero() && !now.Before(job.NextRunAt.Add(backupScheduleGrace)):
		return "overdue", 7
	case job.ScheduledStatus == "failed":
		return "failed", 6
	case job.ScheduledStatus == "success":
		return "ready", 2
	default:
		return "waiting", 4
	}
}

func summarizeBackupSchedule(jobs []models.CronJob, now time.Time) backupScheduleSummary {
	summary := backupScheduleSummary{Status: "unconfigured", Jobs: len(jobs)}
	priority := 0
	for _, job := range jobs {
		if job.Enabled {
			summary.EnabledJobs++
			if job.NextRunAt != nil && !job.NextRunAt.IsZero() &&
				(summary.NextRunAt == nil || job.NextRunAt.Before(*summary.NextRunAt)) {
				summary.NextRunAt = job.NextRunAt
			}
		}
		status, rank := backupScheduleState(job, now)
		if rank > priority {
			priority = rank
			summary.Status, summary.JobID, summary.JobName = status, job.ID, job.Name
			summary.LastDueAt, summary.Error = job.ScheduledDueAt, job.ScheduledError
		}
	}
	return summary
}

func backupPolicyViews(conn *gorm.DB, tenantID uint, policies []models.BackupPolicy) ([]backupPolicyView, error) {
	views := make([]backupPolicyView, 0, len(policies))
	if len(policies) == 0 {
		return views, nil
	}
	ids := make([]uint, 0, len(policies))
	for _, policy := range policies {
		ids = append(ids, policy.ID)
	}
	var jobs []models.CronJob
	if err := conn.Where("tenant_id = ? AND target_type = ? AND target_id IN ?", tenantID, "backup", ids).
		Order("id ASC").Find(&jobs).Error; err != nil {
		return nil, err
	}
	byPolicy := make(map[uint][]models.CronJob)
	for _, job := range jobs {
		byPolicy[job.TargetID] = append(byPolicy[job.TargetID], job)
	}
	drills, err := latestBackupDrills(conn, tenantID, ids)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	for _, policy := range policies {
		views = append(views, backupPolicyView{
			BackupPolicy: policy, Schedule: summarizeBackupSchedule(byPolicy[policy.ID], now), LastDrill: drills[policy.ID],
		})
	}
	return views, nil
}
