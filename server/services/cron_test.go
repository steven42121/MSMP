package services

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"MSMP/server/models"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestNextRunAfter(t *testing.T) {
	after := time.Date(2026, time.December, 3, 10, 14, 35, 500_000_000, time.FixedZone("example", 8*3600))
	cases := []struct {
		name string
		expr string
		want time.Time
	}{
		{"seconds field", "0 */15 * * * *", time.Date(2026, 12, 3, 2, 15, 0, 0, time.UTC)},
		{"UTC default despite caller time zone", "0 0 10 * * *", time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)},
		{"time zone prefix", "CRON_TZ=Asia/Shanghai\t0 30 10 * * *", time.Date(2026, 12, 3, 2, 30, 0, 0, time.UTC)},
		{"legacy descriptor", "@hourly", time.Date(2026, 12, 3, 3, 0, 0, 0, time.UTC)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NextRunAfter(tc.expr, after)
			if err != nil || !got.Equal(tc.want) {
				t.Fatalf("NextRunAfter(%q) = %v, %v; want %v", tc.expr, got, err, tc.want)
			}
		})
	}
	for _, expr := range []string{"", "* * * * *", "CRON_TZ=UTC", "TZ= 0 0 0 * * *", "0 0 0 31 2 *", ",,, * * * * *"} {
		if got, err := NextRunAfter(expr, after); err == nil || !got.IsZero() {
			t.Errorf("invalid expression %q returned %v, %v", expr, got, err)
		}
	}
}

func cronDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "cron.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := database.AutoMigrate(&models.CronJob{}); err != nil {
		t.Fatal(err)
	}
	return database
}

func createCronTestJob(t *testing.T, database *gorm.DB, expr, targetType string, occurrence *time.Time) models.CronJob {
	t.Helper()
	job := models.CronJob{
		TenantID: 1, Name: "probe check", Expression: expr,
		TargetType: targetType, TargetID: 10, Enabled: true, NextRunAt: occurrence,
	}
	if err := database.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	return job
}

func readCronTestJob(t *testing.T, database *gorm.DB, id uint) models.CronJob {
	t.Helper()
	var job models.CronJob
	if err := database.First(&job, id).Error; err != nil {
		t.Fatal(err)
	}
	return job
}

func TestCronClaimSerializesSharedScheduleAndManualRuns(t *testing.T) {
	ctx := context.Background()
	database := cronDatabase(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	next := now.Add(time.Minute)
	job := createCronTestJob(t, database, "0 * * * * *", "probe", &now)
	contender := readCronTestJob(t, database, job.ID)
	claimResults := make(chan struct {
		claimed bool
		err     error
	}, 2)
	for _, contender := range []models.CronJob{job, contender} {
		go func() {
			claimed, err := ClaimCronRun(ctx, database, &contender, &next, now)
			claimResults <- struct {
				claimed bool
				err     error
			}{claimed, err}
		}()
	}
	claims := 0
	for range 2 {
		result := <-claimResults
		if result.err != nil {
			t.Fatal(result.err)
		}
		if result.claimed {
			claims++
		}
	}
	if claims != 1 {
		t.Fatalf("nodes claimed the same occurrence %d times", claims)
	}

	leased := readCronTestJob(t, database, job.ID)
	if leased.RunToken == "" || leased.RunUntil == nil || leased.NextRunAt == nil || !leased.NextRunAt.Equal(next) {
		t.Fatalf("claim was not persisted: %+v", leased)
	}
	if claimed, err := ClaimCronRun(ctx, database, &leased, nil, next); err != nil || claimed {
		t.Fatalf("manual run can overlap scheduled lease: %t, %v", claimed, err)
	}
	if claimed, err := ClaimCronRun(ctx, database, &leased, nil, now.Add(cronRunLease)); err != nil || !claimed {
		t.Fatalf("expired lease did not allow a manual run: %t, %v", claimed, err)
	}
	updated := readCronTestJob(t, database, job.ID)
	if updated.NextRunAt == nil || !updated.NextRunAt.Equal(next) {
		t.Fatalf("manual run changed schedule: %+v", updated.NextRunAt)
	}

	// After the second lease expires, a scheduler that read the original
	// occurrence must still fail even though no worker holds a lease.
	later := now.Add(2 * cronRunLease)
	newNext := later.Add(time.Minute)
	if claimed, err := ClaimCronRun(ctx, database, &contender, &newNext, later); err != nil || claimed {
		t.Fatalf("stale occurrence claimed again: %t, %v", claimed, err)
	}
}

func TestCronBatchResumesOverdueAndRepairsLegacySchedules(t *testing.T) {
	database := cronDatabase(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 3, 10, 0, 3, 0, time.UTC)
	past := now.Add(-15 * time.Minute)
	future := now.Add(10 * time.Minute)
	zero := time.Time{}
	due := createCronTestJob(t, database, "0 * * * * *", "probe", &past)
	legacyNil := createCronTestJob(t, database, "0 * * * * *", "probe", nil)
	legacyZero := createCronTestJob(t, database, "0 * * * * *", "probe", &zero)
	invalid := createCronTestJob(t, database, "CRON_TZ=UTC", "probe", nil)
	createCronTestJob(t, database, "0 * * * * *", "host", &past)
	createCronTestJob(t, database, "0 * * * * *", "probe", &future)
	unbound := createCronTestJob(t, database, "0 * * * * *", "probe", &past)
	if err := database.Model(&unbound).UpdateColumn("target_id", 0).Error; err != nil {
		t.Fatal(err)
	}
	disabled := createCronTestJob(t, database, "0 * * * * *", "probe", &past)
	if err := database.Model(&disabled).UpdateColumn("enabled", false).Error; err != nil {
		t.Fatal(err)
	}

	var started []models.CronJob
	for range 2 {
		err := runCronBatch(ctx, database, func() time.Time { return now }, cronWorkers, func(job models.CronJob) { started = append(started, job) })
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(started) != 1 || started[0].ID != due.ID {
		t.Fatalf("expected only one catch-up run for job %d, got %+v", due.ID, started)
	}
	wantNext := now.Truncate(time.Minute).Add(time.Minute)
	for _, id := range []uint{due.ID, legacyNil.ID, legacyZero.ID} {
		job := readCronTestJob(t, database, id)
		if job.NextRunAt == nil || !job.NextRunAt.Equal(wantNext) {
			t.Fatalf("job %d next=%v, want %v", id, job.NextRunAt, wantNext)
		}
	}
	invalid = readCronTestJob(t, database, invalid.ID)
	if invalid.Enabled || invalid.NextRunAt != nil || invalid.LastStatus != "failed" || invalid.LastError == "" {
		t.Fatalf("invalid legacy schedule did not report why it was disabled: %+v", invalid)
	}
}
