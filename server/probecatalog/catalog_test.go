package probecatalog

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"MSMP/server/plugins"
)

func TestScalarSample(t *testing.T) {
	for _, tc := range []struct {
		body string
		want float64
		ok   bool
	}{
		{"# HELP redis_up description\nredis_up_other 2\nredis_up{instance=\"db\"} 0\nredis_up\t1 1700000000000\n", 1, true},
		{"redis_up{} 0\n", 0, true}, {"redis_up{instance=\"other\"} 0\n", 0, false},
		{"redis_up NaN", 0, false}, {"redis_up 1\nredis_up 0", 0, false}, {"redis_up 1 malformed", 0, false},
	} {
		got, err := scalarSample(strings.NewReader(tc.body), "redis_up")
		if got != tc.want || (err == nil) != tc.ok {
			t.Errorf("body %q: got (%v, %v)", tc.body, got, err)
		}
	}
}

func TestCatalogueAndMetricProbe(t *testing.T) {
	reg := plugins.NewRegistry()
	var usedModule string
	err := reg.RegisterProbe(plugins.ProbePlugin{
		Metadata:        plugins.PluginMeta{ID: "probe-blackbox", ProbeType: "blackbox", Type: plugins.PluginTypeProbe, Name: "Blackbox", ConfigFields: []plugins.ConfigField{{Key: "exporter_url", Required: true}, {Key: "module"}}},
		NormalizeTarget: func(target string, _ map[string]string) (string, error) { return target, nil },
		Run: func(ctx context.Context, req plugins.ProbeRequest) (plugins.ProbeResult, error) {
			usedModule = req.Config["module"]
			return plugins.ProbeResult{Up: true}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if problems := Load(reg, Builtins()); len(problems) > 0 {
		t.Fatal(problems)
	}
	icmp, ok := reg.GetProbe("icmp")
	if !ok || len(icmp.Metadata.ConfigFields) != 1 {
		t.Fatal(icmp)
	}
	_, err = icmp.Run(context.Background(), plugins.ProbeRequest{Config: map[string]string{"module": "override"}})
	if err != nil || usedModule != "icmp" {
		t.Fatalf("module = %q: %v", usedModule, err)
	}

	manifest := `{"version":1,"id":"demo","name":"Demo","description":"Gauge","driver":"prometheus_metric","metric":"app_health","equals":1}`
	files := fstest.MapFS{"a.json": {Data: []byte(manifest)}, "b.json": {Data: []byte(manifest)}, "c.json": {Data: []byte(strings.Replace(manifest, `"metric"`, `"command":"ignored","metric"`, 1))}}
	if problems := Load(reg, files); len(problems) != 2 {
		t.Fatalf("expected duplicate and unknown field diagnostics: %v", problems)
	}
	p, ok := reg.GetProbe("demo")
	if !ok {
		t.Fatal("valid custom check was not registered")
	}
	for _, tc := range []struct {
		status       int
		body         string
		up           bool
		inconclusive bool
	}{
		{200, "app_health 1", true, false}, {200, "app_health 0", false, false}, {200, "# no sample", false, true}, {403, "private", false, true},
	} {
		t.Run(fmt.Sprint(tc.status, tc.body), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			target, err := p.NormalizeTarget(srv.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := p.Run(context.Background(), plugins.ProbeRequest{Target: target, TimeoutSec: 1})
			if got.Up != tc.up || (err != nil) != tc.inconclusive {
				t.Fatalf("result: %+v / %v", got, err)
			}
		})
	}
}
