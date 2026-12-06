package controllers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/services"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupProbeTestDB(t *testing.T) {
	t.Helper()
	previousDB := db.DB
	testDB, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "probes.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := testDB.AutoMigrate(&models.AvailProbe{}); err != nil {
		t.Fatal(err)
	}
	db.DB = testDB
	t.Cleanup(func() {
		db.DB = previousDB
		sqlDB, err := testDB.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
}

func requestProbe(handler http.HandlerFunc, tenant uint, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	ctx := context.WithValue(r.Context(), ContextTenantID, tenant)
	res := httptest.NewRecorder()
	handler(res, r.WithContext(ctx))
	return res
}

func readProbeResponse[T any](t *testing.T, response *httptest.ResponseRecorder, status int) T {
	t.Helper()
	if response.Code != status {
		t.Fatalf("status = %d, want %d; response = %s", response.Code, status, response.Body)
	}
	var value T
	if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestAvailabilityProbeAPI(t *testing.T) {
	setupProbeTestDB(t)
	const tenant = uint(1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer target.Close()

	probe := readProbeResponse[models.AvailProbe](t, requestProbe(ProbesHandler, tenant, http.MethodPost, "/api/probes",
		`{"name":"Health","type":"http","target":"`+target.URL+`","expected_code":200,"enabled":false}`), http.StatusCreated)
	if probe.ID == 0 || probe.Enabled || probe.TimeoutSec != 10 {
		t.Fatalf("unexpected probe defaults: %+v", probe)
	}
	path := "/api/probes/" + strconv.Itoa(int(probe.ID))
	runPath := path + "/run"

	for _, check := range []struct {
		tenant             uint
		method, path, body string
		handler            http.HandlerFunc
		status             int
	}{
		{tenant, http.MethodGet, runPath, "", ProbeRunHandler, http.StatusMethodNotAllowed},
		{tenant + 1, http.MethodPost, runPath, "", ProbeRunHandler, http.StatusNotFound},
		{tenant, http.MethodPost, runPath, "", ProbeRunHandler, http.StatusConflict},
		{tenant, http.MethodPut, path, `{"tenant_id":2}`, ProbeDetailHandler, http.StatusBadRequest},
		{tenant, http.MethodPut, path, `{"timeout_sec":61}`, ProbeDetailHandler, http.StatusBadRequest},
		{tenant, http.MethodPut, path, `{"type":"tcp","target":"example.com:65536"}`, ProbeDetailHandler, http.StatusBadRequest},
	} {
		readProbeResponse[map[string]string](t, requestProbe(check.handler, check.tenant, check.method, check.path, check.body), check.status)
	}

	updated := readProbeResponse[models.AvailProbe](t, requestProbe(ProbeDetailHandler, tenant, http.MethodPut, path, `{"enabled":true}`), http.StatusOK)
	if !updated.Enabled {
		t.Fatal("probe did not enable")
	}
	result := readProbeResponse[services.ProbeResult](t, requestProbe(ProbeRunHandler, tenant, http.MethodPost, runPath, ""), http.StatusOK)
	if result.Up || result.Code != http.StatusServiceUnavailable || result.Error == "" {
		t.Fatalf("unexpected result: %+v", result)
	}
	listed := readProbeResponse[[]models.AvailProbe](t, requestProbe(ProbesHandler, tenant, http.MethodGet, "/api/probes", ""), http.StatusOK)
	if len(listed) != 1 || listed[0].LastStatus != "down" || listed[0].LastRunAt == nil || listed[0].LastError != result.Error {
		t.Fatalf("run result not persisted: %+v", listed)
	}
	edited := readProbeResponse[models.AvailProbe](t, requestProbe(ProbeDetailHandler, tenant, http.MethodPut, path,
		`{"expected_code":503}`), http.StatusOK)
	if edited.LastRunAt != nil || edited.LastStatus != "" || edited.LastError != "" {
		t.Fatalf("previous probe result survived changed configuration: %+v", edited)
	}

	result, err := runAvailabilityProbe(context.Background(), tenant, probe.ID)
	if err != nil || !result.Up {
		t.Fatalf("expected successful scheduled probe: %+v, %v", result, err)
	}
	readProbeResponse[map[string]string](t, requestProbe(ProbeDetailHandler, tenant, http.MethodDelete, path, ""), http.StatusOK)
	readProbeResponse[map[string]string](t, requestProbe(ProbeRunHandler, tenant, http.MethodPost, runPath, ""), http.StatusNotFound)
}

func TestAvailabilityProbeDoesNotPersistOldConfigurationResult(t *testing.T) {
	setupProbeTestDB(t)
	started := make(chan struct{})
	release := make(chan struct{})
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer target.Close()

	probe := models.AvailProbe{TenantID: 1, Name: "Health", Type: "http", Target: target.URL, Enabled: true}
	if err := db.DB.Create(&probe).Error; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	completed := make(chan error, 1)
	go func() {
		_, err := runAvailabilityProbe(ctx, probe.TenantID, probe.ID)
		completed <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("probe never reached target")
	}
	if err := db.DB.Model(&probe).Update("expected_code", 503).Error; err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case err := <-completed:
		if err != errProbeChanged {
			t.Fatalf("expected changed config error, got %v", err)
		}
	case <-ctx.Done():
		t.Fatal("probe did not complete")
	}
	var stored models.AvailProbe
	if err := db.DB.First(&stored, probe.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.LastRunAt != nil || stored.LastStatus != "" {
		t.Fatalf("stale result was persisted: %+v", stored)
	}
}
