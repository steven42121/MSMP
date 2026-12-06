package services

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"MSMP/server/models"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
)

const (
	CronRunTimeout   = 70 * time.Second
	cronRunLease     = 2 * time.Minute
	cronPollInterval = time.Second
	cronWorkers      = 8
)

var cronParser = cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// NextRunAt returns the first occurrence after the current time.
func NextRunAt(expr string) (time.Time, error) {
	return NextRunAfter(expr, time.Now())
}

// NextRunAfter uses UTC by default and honors an explicit CRON_TZ or TZ.
func NextRunAfter(expr string, after time.Time) (time.Time, error) {
	fields := strings.Fields(expr)
	if len(fields) > 0 && (strings.HasPrefix(fields[0], "CRON_TZ=") || strings.HasPrefix(fields[0], "TZ=")) {
		if len(fields) == 1 || strings.HasSuffix(fields[0], "=") {
			return time.Time{}, fmt.Errorf("时区后必须提供定时表达式")
		}
	}
	schedule, err := cronParser.Parse(strings.Join(fields, " "))
	if err != nil {
		return time.Time{}, err
	}
	// A comma-only field can pass robfig's parser with no matching values.
	// Reject it before Next searches the calendar for an impossible match.
	if spec, ok := schedule.(*cron.SpecSchedule); ok &&
		(spec.Second == 0 || spec.Minute == 0 || spec.Hour == 0 || spec.Dom == 0 || spec.Month == 0 || spec.Dow == 0) {
		return time.Time{}, fmt.Errorf("定时表达式字段必须包含有效值")
	}
	next := schedule.Next(after.UTC())
	if next.IsZero() {
		return time.Time{}, fmt.Errorf("定时表达式没有有效的下次运行时间")
	}
	return next.UTC(), nil
}

func SupportedCronTarget(kind string) bool {
	return kind == "probe" || kind == "backup"
}

// ClaimCronRun acquires a database lease on the current configuration. A
// scheduled run also advances the exact occurrence that was read. A manual
// run leaves the schedule alone, including when the task is disabled.
func ClaimCronRun(ctx context.Context, database *gorm.DB, job *models.CronJob, nextRunAt *time.Time, now time.Time) (bool, error) {
	if !SupportedCronTarget(job.TargetType) || job.TargetID == 0 {
		return false, nil
	}
	query := cronJobSnapshot(ctx, database, job, now)
	leaseUntil := now.UTC().Add(cronRunLease)
	token := uuid.NewString()
	updates := map[string]any{"run_token": token, "run_until": leaseUntil}
	if nextRunAt != nil {
		if !job.Enabled || job.NextRunAt == nil || job.NextRunAt.After(now) || !nextRunAt.After(now) {
			return false, nil
		}
		query = sameCronOccurrence(query, job.NextRunAt)
		updates["next_run_at"] = *nextRunAt
		updates["scheduled_due_at"] = *job.NextRunAt
		updates["scheduled_lease_until"] = leaseUntil
		updates["scheduled_status"] = "running"
		updates["scheduled_error"] = ""
	}
	result := query.UpdateColumns(updates)
	if result.Error != nil || result.RowsAffected == 0 {
		return false, result.Error
	}
	job.RunToken = token
	job.RunUntil = &leaseUntil
	if nextRunAt != nil {
		job.NextRunAt = nextRunAt
	}
	return true, nil
}

func cronJobSnapshot(ctx context.Context, database *gorm.DB, job *models.CronJob, now time.Time) *gorm.DB {
	return database.WithContext(ctx).Model(&models.CronJob{}).
		Where("id = ? AND tenant_id = ? AND target_type = ? AND target_id = ? AND expression = ? AND enabled = ?",
			job.ID, job.TenantID, job.TargetType, job.TargetID, job.Expression, job.Enabled).
		Where("(run_until IS NULL OR run_until <= ?)", now.UTC())
}

func sameCronOccurrence(query *gorm.DB, occurrence *time.Time) *gorm.DB {
	if occurrence == nil {
		return query.Where("next_run_at IS NULL")
	}
	return query.Where("next_run_at = ?", *occurrence)
}

// RunCronScheduler polls the shared database until cancellation. Workers claim
// a task immediately before starting, and each node limits concurrent probes.
// execute is responsible for recording the outcome and releasing the lease.
func RunCronScheduler(ctx context.Context, database *gorm.DB, execute func(context.Context, *models.CronJob) error) {
	ticker := time.NewTicker(cronPollInterval)
	defer ticker.Stop()
	active := make(chan struct{}, cronWorkers)
	var workers sync.WaitGroup
	defer workers.Wait()

	for ctx.Err() == nil {
		if available := cap(active) - len(active); available > 0 {
			err := runCronBatch(ctx, database, time.Now, available, func(job models.CronJob) {
				active <- struct{}{}
				workers.Add(1)
				go func() {
					defer workers.Done()
					defer func() { <-active }()
					runCtx, cancel := context.WithTimeout(ctx, CronRunTimeout)
					defer cancel()
					if err := execute(runCtx, &job); err != nil {
						log.Printf("[Cron] job %d: %v", job.ID, err)
					}
				}()
			})
			if err != nil && ctx.Err() == nil {
				log.Printf("[Cron] load due jobs: %v", err)
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runCronBatch(ctx context.Context, database *gorm.DB, clock func() time.Time, limit int, start func(models.CronJob)) error {
	pollAt := clock().UTC()
	var jobs []models.CronJob
	if err := database.WithContext(ctx).Where("enabled = ? AND target_type IN ? AND target_id > 0", true, []string{"probe", "backup"}).
		Where("(next_run_at IS NULL OR next_run_at <= ?)", pollAt).
		Where("(run_until IS NULL OR run_until <= ?)", pollAt).
		Order("next_run_at ASC, id ASC").Limit(limit).Find(&jobs).Error; err != nil {
		return err
	}

	for _, job := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		now := clock().UTC()
		next, err := NextRunAfter(job.Expression, now)
		if err != nil || job.NextRunAt == nil || job.NextRunAt.IsZero() {
			// Older versions recorded NULL or zero instead of an occurrence.
			// Initialize the schedule without inventing a past run.
			updates := map[string]any{"next_run_at": next}
			if err != nil {
				updates = map[string]any{
					"enabled": false, "next_run_at": nil,
					"last_status": "failed", "last_error": fmt.Sprintf("定时表达式无效：%v", err),
				}
			}
			query := sameCronOccurrence(cronJobSnapshot(ctx, database, &job, now), job.NextRunAt)
			if err := query.Updates(updates).Error; err != nil {
				log.Printf("[Cron] repair schedule for job %d: %v", job.ID, err)
			}
			continue
		}

		claimed, err := ClaimCronRun(ctx, database, &job, &next, now)
		if err != nil {
			log.Printf("[Cron] claim job %d: %v", job.ID, err)
			continue
		}
		if claimed {
			start(job)
		}
	}
	return nil
}
