package services

import (
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"MSMP/server/models"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPostgresScheduledClaimAcrossConnections(t *testing.T) {
	raw := os.Getenv("MSMP_TEST_POSTGRES_URL")
	if raw == "" {
		t.Skip("set MSMP_TEST_POSTGRES_URL to a test PostgreSQL instance")
	}
	dsn, err := url.Parse(raw)
	if err != nil || (dsn.Scheme != "postgres" && dsn.Scheme != "postgresql") {
		t.Fatal("MSMP_TEST_POSTGRES_URL must be a PostgreSQL URL")
	}
	open := func(address string) *gorm.DB {
		t.Helper()
		database, err := gorm.Open(postgres.Open(address), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := database.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pool.Close() })
		return database
	}
	admin := open(dsn.String())
	schema := "test_cron_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
			t.Error(err)
		}
	})
	params := dsn.Query()
	params.Set("search_path", schema)
	dsn.RawQuery = params.Encode()
	first, second := open(dsn.String()), open(dsn.String())
	if err := first.AutoMigrate(&models.CronJob{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	due, next := now.Add(-time.Second), now.Add(time.Minute)
	job := createCronTestJob(t, first, "0 * * * * *", "backup", &due)
	type outcome struct {
		claimed bool
		err     error
	}
	results := make(chan outcome, 2)
	for _, node := range []*gorm.DB{first, second} {
		go func() {
			snapshot := job
			claimed, err := ClaimCronRun(t.Context(), node, &snapshot, &next, now)
			results <- outcome{claimed, err}
		}()
	}
	var count int
	for range 2 {
		result := <-results
		if result.claimed {
			count++
		}
		if result.err != nil {
			t.Error(result.err)
		}
	}
	if count != 1 {
		t.Fatalf("expected one scheduled claim, got %d", count)
	}
	claimed := readCronTestJob(t, second, job.ID)
	if claimed.ScheduledStatus != "running" || claimed.ScheduledDueAt == nil || !claimed.ScheduledDueAt.Equal(due) ||
		claimed.ScheduledLeaseUntil == nil || !claimed.ScheduledLeaseUntil.Equal(now.Add(cronRunLease)) {
		t.Fatalf("other node did not see the persisted schedule lease: %+v", claimed)
	}
}
