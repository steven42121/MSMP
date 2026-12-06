package controllers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"MSMP/server/config"
	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/plugins"
	"MSMP/server/services"
	"gorm.io/gorm"
)

func TestScheduledProbeIncidentAndRecovery(t *testing.T) {
	admin, probe, code := setupCronFlow(t)
	if err := db.DB.AutoMigrate(&models.ProbeNotice{}, &models.PluginInstance{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	received := make(chan plugins.Notification, 4)
	var returnedStatus atomic.Int32
	returnedStatus.Store(http.StatusOK)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var n plugins.Notification
		if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
			t.Error(err)
		}
		if returnedStatus.Load() == http.StatusOK {
			received <- n
		}
		w.WriteHeader(int(returnedStatus.Load()))
	}))
	t.Cleanup(hook.Close)
	initCollectors()
	prevCred, prevErr := credService, credInitErr
	t.Cleanup(func() { credService, credInitErr = prevCred, prevErr })
	key, err := services.GenerateCredentialKeyB64()
	if err != nil {
		t.Fatal(err)
	}
	credService, credInitErr = services.NewCredentialService(&config.Config{Security: config.SecurityConfig{CredentialKey: key}})
	if credInitErr != nil {
		t.Fatal(credInitErr)
	}
	meta := (plugins.WebhookPlugin{}).Meta()
	cfg, err := encryptPluginConfig(meta, map[string]string{"url": hook.URL})
	if err != nil {
		t.Fatal(err)
	}
	inst := models.PluginInstance{TenantID: admin.TenantID, Type: "notifier", PluginID: meta.ID, Config: cfg, Enabled: true}
	if err := db.DB.Create(&inst).Error; err != nil {
		t.Fatal(err)
	}
	other := inst
	other.ID, other.TenantID = 0, admin.TenantID+1
	if err := db.DB.Create(&other).Error; err != nil {
		t.Fatal(err)
	}

	job := models.CronJob{TenantID: admin.TenantID, Name: "schedule", Enabled: true,
		Expression: "0 */5 * * * *", TargetType: "probe", TargetID: probe.ID}
	if err := db.DB.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	run := func() {
		t.Helper()
		ok, err := services.ClaimCronRun(ctx, db.DB, &job, nil, time.Now().UTC())
		if err != nil || !ok {
			t.Fatalf("claim run = %v, %v", ok, err)
		}
		if err := ExecuteCronJob(ctx, &job); err != nil {
			t.Fatal(err)
		}
	}
	path := fmt.Sprintf("/api/probes/%d", probe.ID)
	code.Store(http.StatusServiceUnavailable)
	run()
	readProbeResponse[models.AvailProbe](t, requestAsUser(ProbeDetailHandler, http.MethodPut, path, `{"alert_enabled":true}`, admin), http.StatusOK)
	manual := fmt.Sprintf("/api/cron-jobs/%d/run", job.ID)
	readProbeResponse[models.CronJob](t, requestAsUser(CronJobRunHandler, http.MethodPost, manual, "", admin), http.StatusOK)
	run()
	var first models.AvailProbe
	if err := db.DB.First(&first, probe.ID).Error; err != nil || first.AlertFailures != 1 {
		t.Fatalf("manual or pre-opt-in observations counted: %+v, %v", first, err)
	}
	run()
	run()
	code.Store(http.StatusOK)
	readProbeResponse[services.ProbeResult](t, requestAsUser(ProbeRunHandler, http.MethodPost, path+"/run", "", admin), http.StatusOK)
	run()
	run()

	var notices []models.ProbeNotice
	if err := db.DB.Order("id").Find(&notices).Error; err != nil || len(notices) != 2 || notices[0].Recovered ||
		!notices[1].Recovered || notices[0].InstanceID != inst.ID || notices[1].InstanceID != inst.ID {
		t.Fatalf("expected one incident and recovery for the opted-in tenant: %+v, %v", notices, err)
	}
	drain := func(want bool) {
		t.Helper()
		if more, err := processNextProbeNotice(ctx, db.DB); err != nil || more != want {
			t.Fatalf("process next = %v, %v (want %v)", more, err, want)
		}
	}
	returnedStatus.Store(http.StatusBadGateway)
	drain(true)
	drain(false) // recovery waits behind the retried incident
	returnedStatus.Store(http.StatusOK)
	if err := db.DB.Model(&notices[0]).Update("available_at", time.Now().UTC()).Error; err != nil {
		t.Fatal(err)
	}
	drain(true)
	drain(true)
	drain(false)
	if len(received) != 2 {
		t.Fatalf("received %d accepted notifications", len(received))
	}
	if first, second := <-received, <-received; first.Level != "critical" || second.Level != "info" {
		t.Fatalf("unexpected delivery order: %+v, %+v", first, second)
	}
}

func TestProbeNoticeStaleAndDuplicateObservations(t *testing.T) {
	admin, probe, _ := setupCronFlow(t)
	if err := db.DB.AutoMigrate(&models.ProbeNotice{}, &models.PluginInstance{}); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&probe).UpdateColumn("alert_enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	inst := models.PluginInstance{TenantID: admin.TenantID, Type: "notifier", PluginID: "notify-webhook", Enabled: true}
	if err := db.DB.Create(&inst).Error; err != nil {
		t.Fatal(err)
	}
	first := time.Now().UTC().Add(-time.Minute)
	second := first.Add(time.Second)
	for _, ts := range []time.Time{first, first, second, first, second} {
		if err := db.DB.Transaction(func(tx *gorm.DB) error {
			return recordProbeObservation(tx, admin.TenantID, probe.ID, ts, false)
		}); err != nil {
			t.Fatal(err)
		}
	}
	var count int64
	if err := db.DB.Model(&models.ProbeNotice{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("notice count = %d, %v", count, err)
	}
	// A pending notification from before retargeting must never hit its channel.
	path := fmt.Sprintf("/api/probes/%d", probe.ID)
	readProbeResponse[models.AvailProbe](t, requestAsUser(ProbeDetailHandler, http.MethodPut, path, `{"timeout_sec":5}`, admin), http.StatusOK)
	more, err := processNextProbeNotice(context.Background(), db.DB)
	if err != nil || !more {
		t.Fatalf("discard old notice: %v, %v", more, err)
	}
	if err := db.DB.Model(&models.ProbeNotice{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("stale notice was retried, count = %d, %v", count, err)
	}
}
