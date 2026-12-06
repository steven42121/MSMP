package services

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProbeTargetNormalization(t *testing.T) {
	cases := []struct {
		proto, input, want string
	}{
		{"http", "example.com/health?next=https://example.org", "https://example.com/health?next=https://example.org"},
		{"https", "https://[2001:db8::1]:8443/health", "https://[2001:db8::1]:8443/health"},
		{"tcp", "2001:db8::1", "[2001:db8::1]:80"},
		{"ssl", "[2001:db8::1]", "[2001:db8::1]:443"},
		{"tcp", "example.com:65536", ""},
		{"http", "https://user:password@example.com", ""},
		{"https", "ftp://example.com", ""},
	}
	for _, tc := range cases {
		got, err := NormalizeProbeTarget(tc.input, tc.proto)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("NormalizeProbeTarget(%q, %q) = %q, %v; want %q", tc.input, tc.proto, got, err, tc.want)
		}
	}
}

func TestProbeHTTPDoesNotExposeQueryOnConnectionFailure(t *testing.T) {
	target := httptest.NewServer(http.NotFoundHandler())
	target.Close()
	result := ProbeHTTP(context.Background(), target.URL+"?key=private-example", 1, http.StatusOK)
	if result.Up || result.Error == "" || strings.Contains(result.Error, "private-example") {
		t.Fatalf("unexpected connection result: %+v", result)
	}
}

func certificateServer(t *testing.T, expiresIn time.Duration) *httptest.Server {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-48 * time.Hour),
		NotAfter:     time.Now().Add(expiresIn),
	}
	encoded, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	target := httptest.NewUnstartedServer(http.NotFoundHandler())
	target.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{encoded}, PrivateKey: key}}}
	target.StartTLS()
	t.Cleanup(target.Close)
	return target
}

func TestProbeSSLReportsExpiredCertificate(t *testing.T) {
	target := certificateServer(t, -time.Hour)
	result := ProbeSSL(context.Background(), target.Listener.Addr().String(), 1)
	if result.Up || result.Issues != 1 || result.Error != "TLS 证书已过期" {
		t.Fatalf("unexpected expired certificate result: %+v", result)
	}
}

func TestCertificateExpiryUsesThreshold(t *testing.T) {
	target := certificateServer(t, 14*24*time.Hour)
	address := target.Listener.Addr().String()
	if result := probeCertificate(t.Context(), address, 1, 7); !result.Up {
		t.Fatalf("a certificate outside the warning period was flagged: %+v", result)
	}
	if result := probeCertificate(t.Context(), address, 1, 30); result.Up || result.Issues != 14 {
		t.Fatalf("a certificate inside the warning period passed: %+v", result)
	}
	if _, err := certificateMinDays(map[string]string{"min_days": "0"}); err == nil {
		t.Fatal("zero-day warning threshold was accepted")
	}
}
