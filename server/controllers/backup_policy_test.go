package controllers

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"MSMP/server/config"
	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/services"

	"gorm.io/gorm"
)

func TestBackupPolicyCronLifecycle(t *testing.T) {
	admin, _, _ := setupCronFlow(t)
	if err := db.DB.AutoMigrate(&models.Host{}, &models.HostEvent{}, &models.AuditLog{},
		&models.BackupPolicy{}, &models.BackupPolicyRun{}, &models.ChannelBinding{},
		&models.PluginInstance{}, &models.ProbeNotice{}, &models.BackupRecoveryDrill{}); err != nil {
		t.Fatal(err)
	}
	host := models.Host{TenantID: admin.TenantID, UUID: "scheduled-pve", Hostname: "Scheduled PVE"}
	if err := db.DB.Create(&host).Error; err != nil {
		t.Fatal(err)
	}
	previousConfig, previousCred := config.C, services.GlobalCredSvc
	t.Cleanup(func() { config.C, services.GlobalCredSvc = previousConfig, previousCred })
	config.C = &config.Config{Security: config.SecurityConfig{CredentialKey: base64.StdEncoding.EncodeToString(make([]byte, 32))}}
	var err error
	services.GlobalCredSvc, err = services.NewCredentialService(config.C)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := services.GlobalCredSvc.Encrypt("test@pam:fixture-secret")
	if err != nil {
		t.Fatal(err)
	}
	var phase atomic.Int32 // 0: stale archive, 1: unreadable, 2: fresh
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/access/ticket":
			_, _ = w.Write([]byte(`{"data":{"ticket":"fixture-ticket"}}`))
		case "/api2/json/cluster/resources":
			_, _ = w.Write([]byte(`{"data":[{"type":"node","node":"pve","status":"online"},{"type":"qemu","name":"demo","vmid":101}]}`))
		case "/api2/json/nodes/pve/storage":
			_, _ = w.Write([]byte(`{"data":[{"active":1,"storage":"store"}]}`))
		case "/api2/json/nodes/pve/storage/store/content":
			age := 36 * time.Hour
			switch phase.Load() {
			case 1:
				http.Error(w, "fixture-secret", http.StatusForbidden)
				return
			case 2:
				age = time.Hour
			}
			_, _ = fmt.Fprintf(w, `{"data":[{"volid":"store:backup/vm/101/demo","vmid":101,"ctime":%d}]}`, time.Now().Add(-age).Unix())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fixture.Close)
	binding := models.ChannelBinding{TenantID: admin.TenantID, HostID: host.ID, Type: "pve", Address: fixture.URL, Credential: credential, Enabled: true}
	if err := db.DB.Create(&binding).Error; err != nil {
		t.Fatal(err)
	}
	policies := RequireRole([]string{"admin"}, BackupPoliciesHandler)
	policyDetail := RequireRole([]string{"admin"}, BackupPolicyHandler)
	foreign := models.User{ID: 5, TenantID: admin.TenantID + 1, Role: "admin"}
	member := models.User{ID: 6, TenantID: admin.TenantID, Role: "member"}
	body := `{"name":"Backup schedule","host_uuid":"scheduled-pve","platform":"pve","max_age_hours":24}`
	readProbeResponse[map[string]string](t, requestAsUser(policies, "GET", "/api/backup-policies", "", member), http.StatusForbidden)
	readProbeResponse[map[string]string](t, requestAsUser(policies, "POST", "/api/backup-policies", body, foreign), http.StatusBadRequest)
	policy := readProbeResponse[models.BackupPolicy](t, requestAsUser(policies, "POST", "/api/backup-policies", body, admin), http.StatusCreated)
	policyPath := fmt.Sprintf("/api/backup-policies/%d", policy.ID)
	historyPath := policyPath + "/history"
	runPath := policyPath + "/run"
	drillsPath := policyPath + "/drills"
	readProbeResponse[map[string]string](t, requestAsUser(policyDetail, "GET", historyPath, "", foreign), http.StatusNotFound)
	readProbeResponse[map[string]string](t, requestAsUser(policyDetail, "PUT", policyPath, `{"platform":"vsphere"}`, admin), http.StatusBadRequest)
	readProbeResponse[map[string]string](t, requestAsUser(policyDetail, "POST", runPath, "", member), http.StatusForbidden)
	readProbeResponse[map[string]string](t, requestAsUser(policyDetail, "POST", runPath, "", foreign), http.StatusNotFound)
	readProbeResponse[map[string]string](t, requestAsUser(policyDetail, "GET", runPath, "", admin), http.StatusMethodNotAllowed)
	drillBody := fmt.Sprintf(`{"performed_at":%q,"result":"passed","evidence":"Booted isolated restore"}`, time.Now().Add(-time.Hour).UTC().Format(time.RFC3339))
	readProbeResponse[map[string]string](t, requestAsUser(policyDetail, "POST", drillsPath, drillBody, member), http.StatusForbidden)
	readProbeResponse[map[string]string](t, requestAsUser(policyDetail, "POST", drillsPath, drillBody, foreign), http.StatusNotFound)
	readProbeResponse[map[string]string](t, requestAsUser(policyDetail, "POST", drillsPath, `{"result":"passed"}`, admin), http.StatusBadRequest)
	drill := readProbeResponse[models.BackupRecoveryDrill](t, requestAsUser(policyDetail, "POST", drillsPath, drillBody, admin), http.StatusCreated)
	drills := readProbeResponse[[]models.BackupRecoveryDrill](t, requestAsUser(policyDetail, "GET", drillsPath, "", admin), http.StatusOK)
	if len(drills) != 1 || drills[0].ID != drill.ID || drill.CreatedBy != admin.ID {
		t.Fatalf("unexpected recovery drills: %+v", drills)
	}

	directRun := readProbeResponse[models.BackupPolicyRun](t, requestAsUser(policyDetail, "POST", runPath, "", admin), http.StatusCreated)
	if directRun.ID == 0 || directRun.PolicyID != policy.ID || directRun.Status != "success" || directRun.Trigger != "manual" {
		t.Fatalf("unexpected strategy run without a cron job: %+v", directRun)
	}
	if err := db.DB.Model(&binding).UpdateColumn("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	failedRun := readProbeResponse[models.BackupPolicyRun](t, requestAsUser(policyDetail, "POST", runPath, "", admin), http.StatusCreated)
	if failedRun.ID == 0 || failedRun.Status != "error" || failedRun.Trigger != "manual" || failedRun.Error != errBackupChannelMissing.Error() {
		t.Fatalf("failed check did not return a saved record: %+v", failedRun)
	}
	if err := db.DB.Model(&binding).UpdateColumn("enabled", true).Error; err != nil {
		t.Fatal(err)
	}

	jobBody := fmt.Sprintf(`{"name":"Backup check","expression":"0 */15 * * * *","target_type":"backup","target_id":%d}`, policy.ID)
	readProbeResponse[map[string]string](t, requestAsUser(CronJobsHandler, "POST", "/api/cron-jobs", jobBody, foreign), http.StatusBadRequest)
	job := readProbeResponse[models.CronJob](t, requestAsUser(CronJobsHandler, "POST", "/api/cron-jobs", jobBody, admin), http.StatusCreated)
	jobPath := fmt.Sprintf("/api/cron-jobs/%d", job.ID)
	readProbeResponse[map[string]string](t, requestAsUser(policyDetail, "DELETE", policyPath, "", admin), http.StatusConflict)

	readProbeResponse[models.CronJob](t, requestAsUser(CronJobRunHandler, "POST", jobPath+"/run", "", admin), http.StatusOK)
	firstView := readProbeResponse[backupPolicyView](t, requestAsUser(policyDetail, "GET", policyPath, "", admin), http.StatusOK)
	if firstView.Schedule.Status != "waiting" || firstView.Schedule.JobID != job.ID {
		t.Fatalf("manual check changed scheduled state: %+v", firstView.Schedule)
	}
	if firstView.LastDrill == nil || firstView.LastDrill.Result != "passed" || !firstView.LastDrill.PerformedAt.Equal(drill.PerformedAt) {
		t.Fatalf("policy view didn't return the latest drill: %+v", firstView.LastDrill)
	}
	detail := readProbeResponse[models.BackupPolicy](t, requestAsUser(policyDetail, "GET", policyPath, "", admin), http.StatusOK)
	if detail.LastStatus != "success" || detail.LastCounts == nil || detail.LastCounts.Stale != 1 {
		t.Fatalf("unexpected policy result: %+v", detail)
	}
	checkOpen := func(want int64) {
		t.Helper()
		var n int64
		err := db.DB.Model(&models.HostEvent{}).Where("backup_policy_id = ? AND resolved_at IS NULL", policy.ID).Count(&n).Error
		if err != nil || n != want {
			t.Fatalf("found %d open backup events, want %d (%v)", n, want, err)
		}
	}
	checkOpen(0) // A manual run only records evidence.
	runScheduled := func() {
		t.Helper()
		now := time.Now().UTC()
		due, next := now.Add(-time.Minute), now.Add(time.Minute)
		if err := db.DB.Model(&job).UpdateColumn("next_run_at", due).Error; err != nil {
			t.Fatal(err)
		}
		job.NextRunAt = &due
		claimed, err := services.ClaimCronRun(t.Context(), db.DB, &job, &next, now)
		if err != nil || !claimed {
			t.Fatalf("failed claiming automatic backup run: %v", err)
		}
		if err := ExecuteCronJob(t.Context(), &job); err != nil {
			t.Fatal(err)
		}
	}
	runScheduled()
	checkOpen(1)
	phase.Store(1)
	runScheduled()
	checkOpen(1) // Incomplete evidence cannot resolve the existing incident.
	phase.Store(2)
	runScheduled()
	checkOpen(0)
	view := readProbeResponse[backupPolicyView](t, requestAsUser(policyDetail, "GET", policyPath, "", admin), http.StatusOK)
	if view.Schedule.Status != "ready" || view.Schedule.LastDueAt == nil {
		t.Fatalf("scheduled result was not recorded: %+v", view.Schedule)
	}
	history := readProbeResponse[[]models.BackupPolicyRun](t, requestAsUser(policyDetail, "GET", historyPath, "", admin), http.StatusOK)
	var latest services.BackupProbeReport
	if len(history) != 6 || json.Unmarshal(history[0].Report, &latest) != nil || len(latest.Items) != 1 ||
		latest.Items[0].Status != "fresh" || history[0].Trigger != "scheduled" || history[1].Status != "success" ||
		history[3].Trigger != "manual" || history[4].ID != failedRun.ID || history[5].ID != directRun.ID {
		t.Fatalf("unexpected history: %+v", history)
	}

	previous, err := loadBackupPolicy(db.DB, admin.TenantID, policy.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if previous.LastObservedAt == nil {
		t.Fatal("latest scheduled observation was not saved")
	}
	// A slow older-started run may report a later checked_at than the most
	// recent run. Keep its report without reopening the closed incident.
	olderReport := services.BackupProbeReport{CheckedAt: latest.CheckedAt.Add(time.Minute),
		Items: []services.BackupProbeItem{{ID: "101", Status: "stale"}}}
	olderRun := models.BackupPolicyRun{TenantID: admin.TenantID, PolicyID: policy.ID, CheckedAt: olderReport.CheckedAt, Status: "success"}
	olderRun.Report, err = json.Marshal(olderReport)
	if err != nil {
		t.Fatal(err)
	}
	recordOlder := func(tx *gorm.DB) error {
		return recordBackupPolicyRun(tx, previous, &olderRun, olderReport,
			backupHealthCounts(olderReport), previous.LastObservedAt.Add(-time.Minute), true)
	}
	if err := db.DB.Transaction(recordOlder); err != nil {
		t.Fatal(err)
	}
	checkOpen(0)
	detail = readProbeResponse[models.BackupPolicy](t, requestAsUser(policyDetail, "GET", policyPath, "", admin), http.StatusOK)
	if detail.LastCounts == nil || detail.LastCounts.Fresh != 1 {
		t.Fatal("older result replaced newer health")
	}
	detail = readProbeResponse[models.BackupPolicy](t, requestAsUser(policyDetail, "PUT", policyPath, `{"max_age_hours":48}`, admin), http.StatusOK)
	updated, err := loadBackupPolicy(db.DB, admin.TenantID, policy.ID, false)
	if detail.LastCheckedAt != nil || detail.LastCounts != nil || err != nil || updated.ConfigVersion != previous.ConfigVersion+1 {
		t.Fatalf("threshold didn't invalidate previous latest state: %+v, %v", detail, err)
	}
	history = readProbeResponse[[]models.BackupPolicyRun](t, requestAsUser(policyDetail, "GET", historyPath, "", admin), http.StatusOK)
	if len(history) != 7 {
		t.Fatal("threshold edit removed prior evidence")
	}
	if err := db.DB.Transaction(recordOlder); !errors.Is(err, errBackupPolicyChanged) {
		t.Fatalf("prior policy version accepted after threshold change: %v", err)
	}
	if err := db.DB.Model(&binding).UpdateColumn("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	runScheduled()
	if err := db.DB.Model(&binding).UpdateColumn("enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	readProbeResponse[models.BackupPolicyRun](t, requestAsUser(policyDetail, "POST", runPath, "", admin), http.StatusCreated)
	view = readProbeResponse[backupPolicyView](t, requestAsUser(policyDetail, "GET", policyPath, "", admin), http.StatusOK)
	if view.LastStatus != "success" || view.Schedule.Status != "failed" || view.Schedule.Error == "" {
		t.Fatalf("manual success hid the scheduled failure: %+v", view)
	}
	runScheduled()
	view = readProbeResponse[backupPolicyView](t, requestAsUser(policyDetail, "GET", policyPath, "", admin), http.StatusOK)
	if view.Schedule.Status != "ready" || view.Schedule.Error != "" {
		t.Fatalf("scheduled recovery wasn't recorded: %+v", view.Schedule)
	}
	readProbeResponse[map[string]string](t, requestAsUser(CronJobDetailHandler, "DELETE", jobPath, "", admin), http.StatusOK)
	readProbeResponse[map[string]string](t, requestAsUser(policyDetail, "DELETE", policyPath, "", admin), http.StatusOK)
	readProbeResponse[map[string]string](t, requestAsUser(policyDetail, "GET", historyPath, "", admin), http.StatusNotFound)
	if err := db.DB.First(&drill, drill.ID).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("policy deletion left a drill record: %v", err)
	}
}
