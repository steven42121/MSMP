package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/services"

	"gorm.io/gorm"
)

type cronJobInput struct {
	Name        *string `json:"name"`
	Expression  *string `json:"expression"`
	Description *string `json:"description"`
	TargetType  *string `json:"target_type"`
	TargetID    *uint   `json:"target_id"`
	Enabled     *bool   `json:"enabled"`
}

const cronHistoryLimit = 30

func (input cronJobInput) apply(job *models.CronJob) {
	if input.Name != nil {
		job.Name = strings.TrimSpace(*input.Name)
	}
	if input.Expression != nil {
		job.Expression = strings.TrimSpace(*input.Expression)
	}
	if input.Description != nil {
		job.Description = strings.TrimSpace(*input.Description)
	}
	if input.TargetType != nil {
		job.TargetType = *input.TargetType
	}
	if input.TargetID != nil {
		job.TargetID = *input.TargetID
	}
	if input.Enabled != nil {
		job.Enabled = *input.Enabled
	}
}

func (input cronJobInput) onlyDisables() bool {
	return input.Enabled != nil && !*input.Enabled && input.Name == nil &&
		input.Expression == nil && input.Description == nil && input.TargetType == nil && input.TargetID == nil
}

func decodeCronJob(w http.ResponseWriter, r *http.Request) (cronJobInput, bool) {
	var input cronJobInput
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		cronError(w, http.StatusBadRequest, "定时任务参数无效")
		return input, false
	}
	return input, true
}

func validateCronJob(w http.ResponseWriter, r *http.Request, job *models.CronJob, now time.Time) (time.Time, bool) {
	if job.Name == "" || len([]rune(job.Name)) > 128 {
		cronError(w, http.StatusBadRequest, "任务名称应为 1–128 个字符")
		return time.Time{}, false
	}
	if len(job.Expression) > 64 {
		cronError(w, http.StatusBadRequest, "Cron 表达式最多 64 个字符")
		return time.Time{}, false
	}
	next, err := services.NextRunAfter(job.Expression, now)
	if err != nil {
		cronError(w, http.StatusBadRequest, "Cron 表达式无效："+err.Error())
		return time.Time{}, false
	}
	if !services.SupportedCronTarget(job.TargetType) || job.TargetID == 0 {
		cronError(w, http.StatusBadRequest, "请选择可用性探测或备份策略")
		return time.Time{}, false
	}
	if job.TargetType == "backup" {
		_, err := loadBackupPolicy(db.DB.WithContext(r.Context()), job.TenantID, job.TargetID, false)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			cronError(w, http.StatusBadRequest, "所选备份策略不存在")
			return time.Time{}, false
		}
		if err != nil {
			cronError(w, http.StatusInternalServerError, "无法读取备份策略")
			return time.Time{}, false
		}
		return next, true
	}
	var probe models.AvailProbe
	err = db.DB.WithContext(r.Context()).Where("tenant_id = ? AND id = ?", job.TenantID, job.TargetID).First(&probe).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		cronError(w, http.StatusBadRequest, "所选探测不存在")
		return time.Time{}, false
	}
	if err != nil {
		cronError(w, http.StatusInternalServerError, "无法读取探测配置")
		return time.Time{}, false
	}
	if _, ok := pluginReg.GetProbe(probe.Type); !ok {
		cronError(w, http.StatusBadRequest, "所选探测类型不受支持")
		return time.Time{}, false
	}
	if job.Enabled && !probe.Enabled {
		cronError(w, http.StatusBadRequest, "所选探测已停用，请先启用探测")
		return time.Time{}, false
	}
	return next, true
}

func cronError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// Persist the schedule and check the backup reference in one transaction. The
// same row is locked by policy deletion, preventing a concurrent orphan job.
func writeCronJob(conn *gorm.DB, job models.CronJob, write func(*gorm.DB) error) error {
	if job.TargetType != "backup" {
		return write(conn)
	}
	return conn.Transaction(func(tx *gorm.DB) error {
		if err := write(tx); err != nil {
			return err
		}
		_, err := loadBackupPolicy(tx, job.TenantID, job.TargetID, true)
		return err
	})
}

// CronJobsHandler lists this tenant's jobs and creates schedules.
func CronJobsHandler(w http.ResponseWriter, r *http.Request) {
	tenantID := getTenantID(r)
	conn := db.DB.WithContext(r.Context())
	switch r.Method {
	case http.MethodGet:
		jobs := make([]models.CronJob, 0)
		if err := conn.Where("tenant_id = ?", tenantID).Order("created_at DESC, id DESC").Find(&jobs).Error; err != nil {
			cronError(w, http.StatusInternalServerError, "无法加载定时任务")
			return
		}
		writeJSON(w, http.StatusOK, jobs)

	case http.MethodPost:
		input, ok := decodeCronJob(w, r)
		if !ok {
			return
		}
		job := models.CronJob{TenantID: tenantID, TargetType: "probe", Enabled: true}
		input.apply(&job)
		next, ok := validateCronJob(w, r, &job, time.Now())
		if !ok {
			return
		}
		if job.Enabled {
			job.NextRunAt = &next
		}
		err := writeCronJob(conn, job, func(tx *gorm.DB) error { return tx.Create(&job).Error })
		if errors.Is(err, gorm.ErrRecordNotFound) {
			cronError(w, http.StatusConflict, "所选备份策略已删除，请刷新后重试")
			return
		}
		if err != nil {
			cronError(w, http.StatusInternalServerError, "无法创建定时任务")
			return
		}
		writeJSON(w, http.StatusCreated, job)

	default:
		w.Header().Set("Allow", "GET, POST")
		cronError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
	}
}

func readCronJob(w http.ResponseWriter, r *http.Request, suffix string) (models.CronJob, bool) {
	var job models.CronJob
	path := strings.TrimPrefix(r.URL.Path, "/api/cron-jobs/")
	id, err := strconv.ParseUint(strings.TrimSuffix(path, suffix), 10, 64)
	if err != nil || id == 0 {
		cronError(w, http.StatusBadRequest, "任务 ID 无效")
		return job, false
	}
	err = db.DB.WithContext(r.Context()).Where("tenant_id = ? AND id = ?", getTenantID(r), id).First(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		cronError(w, http.StatusNotFound, "定时任务不存在")
		return job, false
	}
	if err != nil {
		cronError(w, http.StatusInternalServerError, "无法读取定时任务")
		return job, false
	}
	return job, true
}

func editableCronJob(conn *gorm.DB, job models.CronJob, now time.Time) *gorm.DB {
	return conn.Model(&models.CronJob{}).
		Where("id = ? AND tenant_id = ? AND updated_at = ?", job.ID, job.TenantID, job.UpdatedAt).
		Where("(run_until IS NULL OR run_until <= ?)", now)
}

func CronJobDetailHandler(w http.ResponseWriter, r *http.Request) {
	job, ok := readCronJob(w, r, "")
	if !ok {
		return
	}
	conn := db.DB.WithContext(r.Context())
	now := time.Now().UTC()

	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, job)

	case http.MethodPut:
		input, ok := decodeCronJob(w, r)
		if !ok {
			return
		}
		previous := job
		input.apply(&job)
		if input.onlyDisables() {
			job.NextRunAt = nil
		} else {
			next, ok := validateCronJob(w, r, &job, now)
			if !ok {
				return
			}
			switch {
			case !job.Enabled:
				job.NextRunAt = nil
			case !previous.Enabled || job.Expression != previous.Expression || job.TargetID != previous.TargetID ||
				job.TargetType != previous.TargetType || job.NextRunAt == nil || job.NextRunAt.IsZero():
				job.NextRunAt = &next
			}
		}
		err := writeCronJob(conn, job, func(tx *gorm.DB) error {
			updates := map[string]any{
				"name": job.Name, "expression": job.Expression, "description": job.Description,
				"target_type": job.TargetType, "target_id": job.TargetID,
				"enabled": job.Enabled, "next_run_at": job.NextRunAt,
				"run_token": "", "run_until": nil, "updated_at": now,
			}
			if job.Expression != previous.Expression || job.TargetID != previous.TargetID ||
				job.TargetType != previous.TargetType || (job.Enabled && !previous.Enabled) {
				updates["scheduled_due_at"], updates["scheduled_lease_until"] = nil, nil
				updates["scheduled_status"], updates["scheduled_error"] = "", ""
			}
			result := editableCronJob(tx, previous, now).Updates(updates)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return gorm.ErrRecordNotFound
			}
			return nil
		})
		if errors.Is(err, gorm.ErrRecordNotFound) {
			cronError(w, http.StatusConflict, "任务正在执行、已更新或目标已删除，请刷新后重试")
			return
		}
		if err != nil {
			cronError(w, http.StatusInternalServerError, "无法更新定时任务")
			return
		}
		job.UpdatedAt = now
		writeJSON(w, http.StatusOK, job)

	case http.MethodDelete:
		err := conn.Transaction(func(tx *gorm.DB) error {
			result := editableCronJob(tx, job, now).Delete(&models.CronJob{})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return gorm.ErrRecordNotFound
			}
			return tx.Where("tenant_id = ? AND cron_job_id = ?", job.TenantID, job.ID).Delete(&models.CronLog{}).Error
		})
		if errors.Is(err, gorm.ErrRecordNotFound) {
			cronError(w, http.StatusConflict, "任务正在执行或已更新，请刷新后重试")
			return
		}
		if err != nil {
			cronError(w, http.StatusInternalServerError, "无法删除定时任务")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"message": "deleted"})

	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		cronError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
	}
}

func CronJobLogsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		cronError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	job, ok := readCronJob(w, r, "/logs")
	if !ok {
		return
	}
	logs := make([]models.CronLog, 0)
	err := db.DB.WithContext(r.Context()).Where("tenant_id = ? AND cron_job_id = ?", job.TenantID, job.ID).
		Order("id DESC").Limit(cronHistoryLimit).Find(&logs).Error
	if err != nil {
		cronError(w, http.StatusInternalServerError, "无法加载执行记录")
		return
	}
	writeJSON(w, http.StatusOK, logs)
}

func CronJobRunHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		cronError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	job, ok := readCronJob(w, r, "/run")
	if !ok {
		return
	}
	if !services.SupportedCronTarget(job.TargetType) || job.TargetID == 0 {
		cronError(w, http.StatusBadRequest, "请先为任务绑定探测或备份策略")
		return
	}
	claimed, err := services.ClaimCronRun(r.Context(), db.DB, &job, nil, time.Now())
	if err != nil {
		cronError(w, http.StatusInternalServerError, "无法启动定时任务")
		return
	}
	if !claimed {
		cronError(w, http.StatusConflict, "任务正在执行或已更新，请刷新后重试")
		return
	}

	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(80 * time.Second))
	if err := executeCronJob(r.Context(), &job, false); err != nil {
		log.Printf("[cron] save run result for job %d: %v", job.ID, err)
		cronError(w, http.StatusInternalServerError, "无法保存执行记录")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// ExecuteCronJob records the outcome of an already claimed run. A failed probe
// is a completed run with a failed result. A non-nil error means saving failed.
func ExecuteCronJob(ctx context.Context, job *models.CronJob) error {
	return executeCronJob(ctx, job, true)
}

type cronOutcome struct {
	status  string
	reason  string
	summary string
	record  func(*gorm.DB) error
}

func probeCronOutcome(ctx context.Context, job *models.CronJob, started time.Time, scheduled bool) cronOutcome {
	result, err := runAvailabilityProbe(ctx, job.TenantID, job.TargetID)
	outcome := cronOutcome{status: "success", summary: fmt.Sprintf("探测成功（%d ms）", result.Latency)}
	if err != nil || !result.Up {
		outcome.status = "failed"
		outcome.reason = result.Error
		if err != nil {
			outcome.reason = err.Error()
		}
		if outcome.reason == "" {
			outcome.reason = "探测未通过"
		}
		outcome.summary = outcome.reason
	}
	if scheduled && err == nil {
		outcome.record = func(tx *gorm.DB) error {
			return recordProbeObservation(tx, job.TenantID, job.TargetID, started, result.Up)
		}
	}
	return outcome
}

func executeCronJob(ctx context.Context, job *models.CronJob, scheduled bool) error {
	started := time.Now().UTC()
	runCtx, cancel := context.WithTimeout(ctx, services.CronRunTimeout)
	var outcome cronOutcome
	if job.TargetType == "backup" {
		outcome = backupCronOutcome(runCtx, job, started, scheduled)
	} else {
		outcome = probeCronOutcome(runCtx, job, started, scheduled)
	}
	cancel()

	finished := time.Now().UTC()
	entry := models.CronLog{
		TenantID: job.TenantID, CronJobID: job.ID, StartedAt: started,
		FinishedAt: &finished, Status: outcome.status, Result: outcome.summary,
	}
	// Finish recording even if its request was canceled or the server is stopping.
	recordCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	err := db.DB.WithContext(recordCtx).Transaction(func(tx *gorm.DB) error {
		finishedState := func() map[string]any {
			updates := map[string]any{"last_status": outcome.status, "last_error": outcome.reason}
			if scheduled {
				updates["scheduled_status"], updates["scheduled_error"] = outcome.status, outcome.reason
				updates["scheduled_lease_until"] = nil
			}
			return updates
		}
		updates := finishedState()
		updates["last_run_at"], updates["run_token"], updates["run_until"] = started, "", nil
		update := tx.Model(&models.CronJob{}).
			Where("id = ? AND tenant_id = ? AND run_token = ?", job.ID, job.TenantID, job.RunToken).
			Updates(updates)
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected != 1 {
			return fmt.Errorf("execution lease for job %d no longer held", job.ID)
		}
		if outcome.record != nil {
			err := outcome.record(tx)
			if errors.Is(err, errBackupPolicyChanged) {
				outcome.status, outcome.reason = "failed", err.Error()
				entry.Status, entry.Result = outcome.status, outcome.reason
				if err := tx.Model(&models.CronJob{}).Where("id = ? AND tenant_id = ?", job.ID, job.TenantID).
					UpdateColumns(finishedState()).Error; err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
		}
		if err := tx.Create(&entry).Error; err != nil {
			return err
		}
		history := tx.Model(&models.CronLog{}).Where("tenant_id = ? AND cron_job_id = ?", job.TenantID, job.ID)
		recent := history.Session(&gorm.Session{}).Select("id").Order("id DESC").Limit(cronHistoryLimit)
		if err := history.Where("id NOT IN (?)", recent).Delete(&models.CronLog{}).Error; err != nil {
			return err
		}
		return nil
	})
	if err == nil {
		job.LastRunAt, job.LastStatus, job.LastError = &started, outcome.status, outcome.reason
		job.RunToken, job.RunUntil = "", nil
	}
	return err
}
