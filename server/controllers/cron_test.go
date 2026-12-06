package controllers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/services"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupCronFlow(t *testing.T) (models.User, models.AvailProbe, *atomic.Int32) {
	t.Helper()
	previous := db.DB
	database, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "cron.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	db.DB = database
	t.Cleanup(func() {
		db.DB = previous
		_ = sqlDB.Close()
	})
	if err := database.AutoMigrate(&models.CronJob{}, &models.CronLog{}, &models.AvailProbe{}); err != nil {
		t.Fatal(err)
	}

	var code atomic.Int32
	code.Store(http.StatusOK)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(int(code.Load()))
	}))
	t.Cleanup(target.Close)
	admin := models.User{ID: 1, TenantID: 42, Role: "admin"}
	probe := models.AvailProbe{
		TenantID: admin.TenantID, Name: "Health check", Type: "http", Target: target.URL,
		Enabled: true, TimeoutSec: 2, ExpectedCode: http.StatusOK,
	}
	if err := database.Create(&probe).Error; err != nil {
		t.Fatal(err)
	}
	return admin, probe, &code
}

func TestCronManualRunAndScheduleLifecycle(t *testing.T) {
	admin, probe, code := setupCronFlow(t)
	payload := fmt.Sprintf(`{"name":"Health check","expression":"0 */5 * * * *","target_id":%d,"enabled":false}`, probe.ID)
	if rec := requestAsUser(CronJobsHandler, "POST", "/api/cron-jobs",
		fmt.Sprintf(`{"name":"Bad expression","expression":"CRON_TZ=UTC","target_id":%d}`, probe.ID), admin); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid expression: got %d, %s", rec.Code, rec.Body)
	}
	foreign := models.User{ID: 2, TenantID: 43, Role: "admin"}
	if rec := requestAsUser(CronJobsHandler, "POST", "/api/cron-jobs", payload, foreign); rec.Code != http.StatusBadRequest {
		t.Fatalf("cross-tenant probe binding: got %d, %s", rec.Code, rec.Body)
	}

	rec := requestAsUser(CronJobsHandler, "POST", "/api/cron-jobs", payload, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: got %d, %s", rec.Code, rec.Body)
	}
	var job models.CronJob
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil || job.Enabled || job.NextRunAt != nil {
		t.Fatalf("expected saved paused job: %+v, %v", job, err)
	}
	path := fmt.Sprintf("/api/cron-jobs/%d", job.ID)
	if rec := requestAsUser(CronJobRunHandler, "GET", path+"/run", "", admin); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("run GET: got %d", rec.Code)
	}
	if rec := requestAsUser(CronJobLogsHandler, "GET", path+"/logs", "", foreign); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant history: got %d", rec.Code)
	}

	// Older history is pruned when a new result is written.
	logs := make([]models.CronLog, cronHistoryLimit)
	for index := range logs {
		logs[index] = models.CronLog{TenantID: admin.TenantID, CronJobID: job.ID,
			StartedAt: time.Now().Add(-time.Hour), Status: "success"}
	}
	if err := db.DB.Create(&logs).Error; err != nil {
		t.Fatal(err)
	}

	code.Store(http.StatusServiceUnavailable)
	rec = requestAsUser(CronJobRunHandler, "POST", path+"/run", "", admin)
	if rec.Code != http.StatusOK {
		t.Fatalf("run: got %d, %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil || job.LastStatus != "failed" ||
		job.LastError == "" || job.LastRunAt == nil || job.NextRunAt != nil {
		t.Fatalf("failed probe did not record its result or changed the schedule: %+v, %v", job, err)
	}
	rec = requestAsUser(CronJobLogsHandler, "GET", path+"/logs", "", admin)
	var history []models.CronLog
	if err := json.Unmarshal(rec.Body.Bytes(), &history); rec.Code != http.StatusOK || err != nil ||
		len(history) != cronHistoryLimit || history[0].Status != "failed" || history[0].FinishedAt == nil {
		t.Fatalf("history: got %d, %s, %v", rec.Code, rec.Body, err)
	}
	var count int64
	if err := db.DB.Model(&models.CronLog{}).Count(&count).Error; err != nil || count != cronHistoryLimit {
		t.Fatalf("storage did not prune history: count=%d, %v", count, err)
	}

	rec = requestAsUser(CronJobDetailHandler, "PUT", path, `{"enabled":true}`, admin)
	if err := json.Unmarshal(rec.Body.Bytes(), &job); rec.Code != http.StatusOK || err != nil ||
		!job.Enabled || job.NextRunAt == nil || job.NextRunAt.IsZero() {
		t.Fatalf("resume: got %d, %s, %v", rec.Code, rec.Body, err)
	}
	if rec := requestAsUser(CronJobDetailHandler, "DELETE", path, "", admin); rec.Code != http.StatusOK {
		t.Fatalf("delete: got %d, %s", rec.Code, rec.Body)
	}
	if err := db.DB.Model(&models.CronLog{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("deleted job left history: count=%d, %v", count, err)
	}
}

func TestCronScheduledRunExecutesProbe(t *testing.T) {
	admin, probe, _ := setupCronFlow(t)
	due := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	job := models.CronJob{TenantID: admin.TenantID, Name: "Due check", Enabled: true,
		Expression: "0 */5 * * * *", TargetType: "probe", TargetID: probe.ID, NextRunAt: &due}
	if err := db.DB.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan struct{})
	executed := make(chan error, 1)
	go func() {
		defer close(done)
		services.RunCronScheduler(ctx, db.DB, func(ctx context.Context, job *models.CronJob) error {
			err := ExecuteCronJob(ctx, job)
			executed <- err
			return err
		})
	}()
	defer func() {
		cancel()
		<-done
	}()
	select {
	case err := <-executed:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("due task was not executed")
	}

	var savedJob models.CronJob
	if err := db.DB.First(&savedJob, job.ID).Error; err != nil || savedJob.LastStatus != "success" ||
		savedJob.NextRunAt == nil || !savedJob.NextRunAt.After(due) || savedJob.RunUntil != nil {
		t.Fatalf("scheduled run did not advance or release: %+v, %v", savedJob, err)
	}
	var savedProbe models.AvailProbe
	if err := db.DB.First(&savedProbe, probe.ID).Error; err != nil || savedProbe.LastStatus != "up" || savedProbe.LastRunAt == nil {
		t.Fatalf("scheduled run did not save probe status: %+v, %v", savedProbe, err)
	}
}
