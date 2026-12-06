package services

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBlackboxValidation(t *testing.T) {
	config := map[string]string{"exporter_url": "https://monitor.example", "module": "my_dns_v2"}
	for _, target := range []string{"dns.example.", "dns.example:53", "2001:db8::5", "[2001:db8::5]:53", "https://test.example/?a=1&b=2"} {
		if got, err := NormalizeBlackbox(target, config); err != nil || got != target {
			t.Errorf("target %q: got %q, %v", target, got, err)
		}
	}
	for _, target := range []string{"", "host/name", "host:65536", "ftp://example.org", "a:\nb", "https://username:password@example.org"} {
		if _, err := NormalizeBlackbox(target, config); err == nil {
			t.Errorf("invalid target accepted: %q", target)
		}
	}
	for _, address := range []string{"", "example.org", "https://example.org?", "https://example.org:65536/probe", "ftp://example.org", "https://a:b@example.org/probe", "http://example.org/#fragment"} {
		if _, err := NormalizeBlackbox("example.org", map[string]string{"exporter_url": address, "module": "http_2xx"}); err == nil {
			t.Errorf("invalid exporter URL accepted: %q", address)
		}
	}
	for _, module := range []string{"", "bad\nmodule", strings.Repeat("a", 257)} {
		if _, err := NormalizeBlackbox("example.org", map[string]string{"exporter_url": "https://monitor.example", "module": module}); err == nil {
			t.Errorf("invalid module accepted: %q", module)
		}
	}
}

func TestBlackboxSuccess(t *testing.T) {
	for _, tc := range []struct {
		body string
		up   bool
		ok   bool
	}{
		{"# HELP probe_success status\nother_probe_success 0\nprobe_success 1\n", true, true},
		{"probe_success{module=\"a b\", site=\"x\"} 0 1787000000\n", false, true},
		{"probe_success\t1.0e0", true, true},
		{"probe_success_total 1", false, false},
		{"probe_success 1\nprobe_success 0", false, false},
		{"# probe_success 1", false, false},
		{"probe_success{bad} 1", false, false},
		{"probe_success 0.5", false, false},
		{"probe_success NaN", false, false},
		{"probe_success 1.0 corrupt", false, false},
	} {
		up, err := blackboxSuccess(tc.body)
		if up != tc.up || (err == nil) != tc.ok {
			t.Errorf("blackboxSuccess(%q) = %t, %v", tc.body, up, err)
		}
	}
}

func TestRunBlackboxCustomModule(t *testing.T) {
	const target = "https://site.example/health?next=%2F&part=two"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("target") != target || r.URL.Query().Get("module") != "custom_health" ||
			r.URL.Path != "/tools/probe" || r.Header.Get("X-Prometheus-Scrape-Timeout-Seconds") != "3" {
			t.Errorf("unexpected exporter request: %s, %v", r.URL, r.Header)
		}
		fmt.Fprintln(w, "# TYPE probe_success gauge\nprobe_success 0")
	}))
	defer server.Close()
	result, err := RunBlackbox(context.Background(), target, 3, map[string]string{"exporter_url": server.URL + "/tools/probe", "module": "custom_health"})
	if err != nil || result.Up || result.Error == "" {
		t.Fatalf("expected valid down result, got %+v, %v", result, err)
	}
}

func TestRunBlackboxExporterErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/probe":
			fmt.Fprint(w, "probe_success 1\n")
		case "/redirect":
			http.Redirect(w, r, "/probe", http.StatusFound)
		case "/oversize":
			fmt.Fprint(w, "probe_success 1\n", strings.Repeat(" ", maxBlackboxResponse))
		default:
			http.Error(w, "sensitive-error-detail", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	cfg := map[string]string{"exporter_url": server.URL, "module": "http_2xx"}
	result, err := RunBlackbox(context.Background(), "test.example", 2, cfg)
	if err != nil || !result.Up {
		t.Fatalf("base URL did not reach /probe: %+v, %v", result, err)
	}
	for _, path := range []string{"/redirect", "/oversize", "/unknown"} {
		cfg["exporter_url"] = server.URL + path
		_, err := RunBlackbox(context.Background(), "test.example", 2, cfg)
		if err == nil || strings.Contains(err.Error(), "sensitive-error-detail") {
			t.Errorf("%s: expected sanitised exporter error, got %v", path, err)
		}
	}
}

func TestRunBlackboxRefusesUntrustedTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "probe_success 1\n")
	}))
	defer server.Close()
	config := map[string]string{"exporter_url": server.URL, "module": "http_2xx"}
	result, err := RunBlackbox(context.Background(), "https://test.example/?token=private", 2, config)
	if err == nil || result.Up || strings.Contains(err.Error(), "private") {
		t.Fatalf("unexpected result for untrusted certificate: %+v, %v", result, err)
	}
}
