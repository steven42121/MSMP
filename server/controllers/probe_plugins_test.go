package controllers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"MSMP/server/models"
	"MSMP/server/plugins"
)

func TestProbePluginBlackboxLifecycle(t *testing.T) {
	setupProbeTestDB(t)
	types := readProbeResponse[[]plugins.PluginMeta](t, requestProbe(ProbeTypesHandler, 1, http.MethodGet, "/api/probes/types", ""), http.StatusOK)
	var found bool
	for _, p := range types {
		if p.ProbeType == "blackbox" && p.Driver == "blackbox" && len(p.ConfigFields) == 2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing executable plugin in catalogue: %+v", types)
	}

	const target = "https://example.com/health?include=a&group=b"
	var observed atomic.Int32
	var responseStatus atomic.Int32
	responseStatus.Store(http.StatusOK)
	exporter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls := observed.Add(1)
		module := "http_2xx"
		if calls > 1 {
			module = "other"
		}
		if r.URL.Path != "/probe" || r.URL.Query().Get("target") != target || r.URL.Query().Get("module") != module {
			t.Errorf("wrong exporter request %s", r.URL)
		}
		w.WriteHeader(int(responseStatus.Load()))
		fmt.Fprintln(w, "probe_success 0")
	}))
	defer exporter.Close()
	probe := readProbeResponse[models.AvailProbe](t, requestProbe(ProbesHandler, 1, http.MethodPost, "/api/probes", `{"name":"Web","type":"blackbox","target":"`+target+`","config":{"exporter_url":"`+exporter.URL+`"}}`), http.StatusCreated)
	if probe.Config["module"] != "http_2xx" {
		t.Fatalf("missing default module: %+v", probe.Config)
	}
	path := "/api/probes/" + strconv.Itoa(int(probe.ID))
	run := path + "/run"
	readProbeResponse[map[string]string](t, requestProbe(ProbeRunHandler, 2, http.MethodPost, run, ""), http.StatusNotFound)
	result := readProbeResponse[plugins.ProbeResult](t, requestProbe(ProbeRunHandler, 1, http.MethodPost, run, ""), http.StatusOK)
	if result.Up || result.Error == "" {
		t.Fatalf("invalid down result: %+v", result)
	}
	list := func() models.AvailProbe {
		return readProbeResponse[[]models.AvailProbe](t, requestProbe(ProbesHandler, 1, http.MethodGet, "/api/probes", ""), http.StatusOK)[0]
	}
	if got := list(); got.LastStatus != "down" || got.Config["exporter_url"] != exporter.URL {
		t.Fatalf("unexpected persisted settings/result: %+v", got)
	}
	readProbeResponse[map[string]string](t, requestProbe(ProbeDetailHandler, 1, http.MethodPut, path, `{"config":{"exporter_url":"`+exporter.URL+`","typo":"abc"}}`), http.StatusBadRequest)
	readProbeResponse[models.AvailProbe](t, requestProbe(ProbeDetailHandler, 1, http.MethodPut, path, `{"config":{"exporter_url":"`+exporter.URL+`","module":"other"}}`), http.StatusOK)
	if got := list(); got.LastRunAt != nil || got.LastStatus != "" || got.Config["module"] != "other" {
		t.Fatalf("retained stale result after editing module: %+v", got)
	}
	responseStatus.Store(http.StatusServiceUnavailable)
	readProbeResponse[map[string]string](t, requestProbe(ProbeRunHandler, 1, http.MethodPost, run, ""), http.StatusBadGateway)
	if got := list(); got.LastStatus != "error" || got.LastRunAt == nil {
		t.Fatalf("unavailable exporter should show operational error: %+v", got)
	}
	edited := readProbeResponse[models.AvailProbe](t, requestProbe(ProbeDetailHandler, 1, http.MethodPut, path, `{"type":"http"}`), http.StatusOK)
	if len(edited.Config) > 0 || len(list().Config) > 0 {
		t.Fatalf("retained prior plugin configuration: %+v", edited)
	}
}
