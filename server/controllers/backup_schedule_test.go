package controllers

import (
	"testing"
	"time"

	"MSMP/server/models"
)

func TestBackupScheduleStates(t *testing.T) {
	now := time.Date(2026, 12, 7, 6, 0, 0, 0, time.UTC)
	past, overdue, future := now.Add(-time.Second), now.Add(-2*time.Minute), now.Add(time.Minute)
	cases := []struct {
		want string
		jobs []models.CronJob
	}{
		{"unconfigured", nil},
		{"paused", []models.CronJob{{ID: 1, ScheduledStatus: "failed"}}},
		{"waiting", []models.CronJob{{ID: 1, Enabled: true, LastStatus: "success", NextRunAt: &past}}},
		{"running", []models.CronJob{{ID: 1, Enabled: true, ScheduledStatus: "running", ScheduledLeaseUntil: &future}}},
		{"interrupted", []models.CronJob{{ID: 1, Enabled: true, ScheduledStatus: "running", ScheduledLeaseUntil: &past, RunUntil: &future}}},
		{"overdue", []models.CronJob{{ID: 1, Enabled: true, NextRunAt: &overdue}}},
		{"failed", []models.CronJob{{ID: 1, Enabled: true, ScheduledStatus: "failed", LastStatus: "success"}}},
		{"ready", []models.CronJob{{ID: 1, Enabled: true, ScheduledStatus: "success", NextRunAt: &future}}},
	}
	for _, test := range cases {
		t.Run(test.want, func(t *testing.T) {
			if got := summarizeBackupSchedule(test.jobs, now); got.Status != test.want {
				t.Fatalf("state = %+v, want %s", got, test.want)
			}
		})
	}
	jobs := []models.CronJob{
		{ID: 1, Enabled: true, ScheduledStatus: "success", NextRunAt: &future},
		{ID: 2, Enabled: true, NextRunAt: &overdue},
	}
	if got := summarizeBackupSchedule(jobs, now); got.JobID != 2 || got.EnabledJobs != 2 ||
		got.NextRunAt == nil || !got.NextRunAt.Equal(overdue) {
		t.Fatalf("summary does not link to the overdue task: %+v", got)
	}
}
