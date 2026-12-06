package controllers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"MSMP/server/config"
	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/services"
)

func TestBackupProbeUsesAuthorizedHostChannel(t *testing.T) {
	setupProbeTestDB(t)
	if err := db.DB.AutoMigrate(&models.Host{}, &models.ChannelBinding{}, &models.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	host := models.Host{TenantID: 1, UUID: "pve-test", Hostname: "local"}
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
	var requests atomic.Int32
	var unavailable atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api2/json/access/ticket", func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.FormValue("password") != "fixture-secret" {
			t.Error("unexpected credential")
		}
		_, _ = w.Write([]byte(`{"data":{"ticket":"fixture-ticket"}}`))
	})
	mux.HandleFunc("GET /api2/json/cluster/resources", func(w http.ResponseWriter, r *http.Request) {
		if unavailable.Load() {
			http.Error(w, "fixture-secret", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	binding := models.ChannelBinding{TenantID: 1, HostID: host.ID, Type: "pve", Address: server.URL, Credential: credential, Enabled: true}
	if err := db.DB.Create(&binding).Error; err != nil {
		t.Fatal(err)
	}
	path := "/api/hosts/pve-test/backup-probe?platform=pve"
	check := func(method, url, role string, tenant uint, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, url, nil)
		ctx := context.WithValue(r.Context(), ContextTenantID, tenant)
		r = r.WithContext(context.WithValue(ctx, ContextUserRole, role))
		w := httptest.NewRecorder()
		HostDetailHandler(w, r)
		if w.Code != status || strings.Contains(w.Body.String(), "fixture-secret") || strings.Contains(w.Body.String(), "fixture-ticket") {
			t.Fatalf("unexpected response: %d %s", w.Code, w.Body.String())
		}
		return w
	}
	check(http.MethodGet, path, "viewer", 1, http.StatusForbidden)
	check(http.MethodGet, path, "admin", 2, http.StatusNotFound)
	check(http.MethodPost, path, "admin", 1, http.StatusMethodNotAllowed)
	check(http.MethodGet, path+"&max_age_hours=0", "admin", 1, http.StatusBadRequest)
	check(http.MethodGet, strings.ReplaceAll(path, "platform=pve", "platform=unknown"), "admin", 1, http.StatusBadRequest)
	if requests.Load() != 0 {
		t.Fatal("invalid request contacted upstream")
	}
	w := check(http.MethodGet, path, "admin", 1, http.StatusOK)
	var report services.BackupProbeReport
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil || report.Platform != "pve" || report.MaxAgeHours != 24 || report.Items == nil || len(report.Warnings) == 0 {
		t.Fatalf("invalid report: %+v, %v", report, err)
	}
	unavailable.Store(true)
	check(http.MethodGet, path, "admin", 1, http.StatusBadGateway)
	if err := db.DB.Model(&binding).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	check(http.MethodGet, path, "admin", 1, http.StatusBadRequest)
	if requests.Load() != 2 {
		t.Fatal("disabled binding contacted upstream")
	}
}
