package controllers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"MSMP/server/config"
	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/plugins"
	"MSMP/server/services"

	"gorm.io/gorm"
)

func TestBackupIncidentTracksEvidenceAndRoutesDeliveries(t *testing.T) {
	setupProbeTestDB(t)
	if err := db.DB.AutoMigrate(&models.BackupPolicy{}, &models.HostEvent{}, &models.ProbeNotice{}, &models.PluginInstance{}, &models.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	admin := models.User{ID: 9, TenantID: 1, Role: "admin"}
	received := make(chan plugins.Notification, 6)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var notification plugins.Notification
		if err := json.NewDecoder(r.Body).Decode(&notification); err != nil {
			t.Error(err)
		}
		received <- notification
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hook.Close()
	initCollectors()
	oldCredential, oldErr := credService, credInitErr
	t.Cleanup(func() { credService, credInitErr = oldCredential, oldErr })
	key, err := services.GenerateCredentialKeyB64()
	if err != nil {
		t.Fatal(err)
	}
	credService, err = services.NewCredentialService(&config.Config{Security: config.SecurityConfig{CredentialKey: key}})
	if err != nil {
		t.Fatal(err)
	}
	credInitErr = nil
	meta := (plugins.WebhookPlugin{}).Meta()
	ciphertext, err := encryptPluginConfig(meta, map[string]string{"url": hook.URL})
	if err != nil {
		t.Fatal(err)
	}
	channels := []models.PluginInstance{
		{TenantID: 1, Type: "notifier", Name: "值班群", Enabled: true, PluginID: meta.ID, Config: ciphertext},
		{TenantID: 1, Type: "notifier", Name: "其他群", Enabled: true, PluginID: meta.ID, Config: ciphertext},
		{TenantID: 2, Type: "notifier", Name: "其他租户", Enabled: true, PluginID: meta.ID, Config: ciphertext},
	}
	if err := db.DB.Create(&channels).Error; err != nil {
		t.Fatal(err)
	}
	policy := models.BackupPolicy{TenantID: 1, HostID: 1, HostUUID: "local", Name: "业务备份",
		Platform: "pve", MaxAgeHours: 24, ConfigVersion: 1, AlertEnabled: true, NotifyInstanceID: &channels[0].ID}
	if err := db.DB.Create(&policy).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	observe := func(items ...services.BackupProbeItem) {
		t.Helper()
		now = now.Add(time.Second)
		if err := db.DB.Transaction(func(tx *gorm.DB) error {
			return enqueueBackupEvents(tx, policy, services.BackupProbeReport{CheckedAt: now, Items: items})
		}); err != nil {
			t.Fatal(err)
		}
	}
	active := func(user models.User) int {
		t.Helper()
		res := requestAsUser(AlertsHandler, http.MethodGet, "/api/alerts?source=backup&ack=false&page_size=5", "", user)
		return readProbeResponse[struct{ Total int }](t, res, http.StatusOK).Total
	}
	observe(services.BackupProbeItem{ID: "100", Status: "unknown"})
	observe(services.BackupProbeItem{ID: "100", Status: "missing"}, services.BackupProbeItem{ID: "101", Status: "stale"})
	observe(services.BackupProbeItem{ID: "100", Status: "fresh"}) // VM 101 disappeared from inventory
	observe(services.BackupProbeItem{ID: "101", Status: "unknown"})
	if got := active(admin); got != 1 {
		t.Fatalf("active alerts = %d before recovery", got)
	}
	member, outsider := admin, admin
	member.Role, outsider.TenantID = "member", 2
	if active(member) != 0 || active(outsider) != 0 {
		t.Fatal("backup alert leaked across role or tenant")
	}
	var event models.HostEvent
	if err := db.DB.First(&event).Error; err != nil || event.ResolvedAt != nil {
		t.Fatalf("unexpected event %+v: %v", event, err)
	}
	ackPath := fmt.Sprintf("/api/alerts/%d/ack", event.ID)
	readProbeResponse[map[string]string](t, requestAsUser(AlertDetailHandler, http.MethodPost, ackPath, "", member), http.StatusNotFound)
	readProbeResponse[map[string]string](t, requestAsUser(AlertDetailHandler, http.MethodPost, ackPath, "", admin), http.StatusOK)
	readProbeResponse[map[string]string](t, requestAsUser(AlertDetailHandler, http.MethodPost, ackPath, "", admin), http.StatusConflict)
	observe(services.BackupProbeItem{ID: "101", Status: "fresh"})
	observe(services.BackupProbeItem{ID: "101", Status: "fresh"})
	if err := db.DB.First(&event, event.ID).Error; err != nil || event.ResolvedAt == nil ||
		event.AcknowledgedBy == nil || *event.AcknowledgedBy != admin.ID {
		t.Fatalf("expected acknowledged and resolved event: %+v, %v", event, err)
	}

	for _, want := range []bool{true, true, false} {
		if more, err := processNextProbeNotice(context.Background(), db.DB); err != nil || more != want {
			t.Fatalf("process queue = %v, %v, want %v", more, err, want)
		}
	}
	if len(received) != 2 {
		t.Fatalf("want one message per transition on the selected channel, got %d", len(received))
	}
	if first, second := <-received, <-received; first.Title != "备份异常" || second.Title != "备份恢复" {
		t.Fatalf("unexpected order: %+v, %+v", first, second)
	}
	deliveriesPath := fmt.Sprintf("/api/alerts/%d/deliveries", event.ID)
	delivery := readProbeResponse[[]struct {
		State    string
		Attempts int
	}](t,
		requestAsUser(AlertDetailHandler, http.MethodGet, deliveriesPath, "", admin), http.StatusOK)
	if len(delivery) != 2 || delivery[0].State != "sent" || delivery[1].Attempts != 1 {
		t.Fatalf("unexpected delivery history: %+v", delivery)
	}
}
