// Package services 提供可用性探测服务。
package services

import (
	"context"

	"MSMP/server/plugins"
	"crypto/tls"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ProbeResult 单次探测结果。
type ProbeResult = plugins.ProbeResult

// ProbeHTTP 探测 HTTP/HTTPS 端点。
func ProbeHTTP(ctx context.Context, target string, timeoutSec, expectedCode int) ProbeResult {
	start := time.Now()
	client := &http.Client{
		Timeout: time.Duration(timeoutSec) * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
			DisableKeepAlives: true,
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return ProbeResult{Latency: time.Since(start).Milliseconds(), Error: "HTTP 探测地址无效"}
	}
	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		// HTTP errors can contain the full request URL, including query values.
		return ProbeResult{Latency: latency, Error: probeConnectionError(err)}
	}
	defer resp.Body.Close()
	code := resp.StatusCode
	if expectedCode > 0 && code != expectedCode {
		return ProbeResult{Latency: latency, Code: code, Error: fmt.Sprintf("HTTP 状态码为 %d，预期为 %d", code, expectedCode)}
	}
	return ProbeResult{Up: true, Latency: latency, Code: code}
}

// ProbeTCP 探测 TCP 端口连通性。
func ProbeTCP(ctx context.Context, target string, timeoutSec int) ProbeResult {
	start := time.Now()
	dialer := net.Dialer{Timeout: time.Duration(timeoutSec) * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", target)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return ProbeResult{Latency: latency, Error: probeConnectionError(err)}
	}
	conn.Close()
	return ProbeResult{Up: true, Latency: latency}
}

// ProbeSSL 探测 SSL 证书有效期。
func ProbeSSL(ctx context.Context, target string, timeoutSec int) ProbeResult {
	return probeCertificate(ctx, target, timeoutSec, 0)
}

func probeCertificate(ctx context.Context, target string, timeoutSec, minDays int) ProbeResult {
	start := time.Now()
	dialer := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: time.Duration(timeoutSec) * time.Second},
		// Inspect the certificate even when it is self-signed or expired.
		Config: &tls.Config{InsecureSkipVerify: true},
	}
	conn, err := dialer.DialContext(ctx, "tcp", target)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return ProbeResult{Latency: latency, Error: probeConnectionError(err)}
	}
	defer conn.Close()

	certificates := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certificates) == 0 {
		return ProbeResult{Latency: latency, Error: "服务端未提供 TLS 证书"}
	}
	cert := certificates[0]
	now := time.Now()
	if now.Before(cert.NotBefore) {
		return ProbeResult{Latency: latency, Error: "TLS 证书尚未生效"}
	}
	remainingDays := cert.NotAfter.Sub(now).Hours() / 24
	if remainingDays <= 0 {
		return ProbeResult{Latency: latency, Issues: int(math.Ceil(-remainingDays)), Error: "TLS 证书已过期"}
	}
	if remainingDays < float64(minDays) {
		return ProbeResult{Latency: latency, Issues: int(math.Ceil(remainingDays)),
			Error: fmt.Sprintf("TLS 证书剩余有效期少于 %d 天", minDays)}
	}
	result := ProbeResult{Up: true, Latency: latency}
	if remainingDays < 30 {
		result.Issues = int(math.Ceil(remainingDays))
	}
	return result
}

// NormalizeProbeTarget 规范化探测目标地址。
func NormalizeProbeTarget(target, proto string) (string, error) {
	target = strings.TrimSpace(target)
	switch proto {
	case "http", "https":
		scheme, _, explicit := strings.Cut(target, "://")
		if !explicit || strings.ContainsAny(scheme, "/?#") {
			target = "https://" + target // 默认为 HTTPS，兼容已保存的无协议地址。
		}
		u, err := url.Parse(target)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !validProbeHost(u.Hostname()) || u.User != nil {
			return "", errors.New("请输入不含用户名和密码的 HTTP 或 HTTPS 地址")
		}
		if port := u.Port(); strings.HasSuffix(u.Host, ":") || (port != "" && !validProbePort(port)) {
			return "", errors.New("端口必须为 1 到 65535")
		}
		return u.String(), nil
	case "tcp", "ssl":
		host, port, err := net.SplitHostPort(target)
		if err != nil {
			host = target
			if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
				host = host[1 : len(host)-1]
			}
			port = "80"
			if proto == "ssl" {
				port = "443"
			}
		}
		if !validProbeHost(host) {
			return "", errors.New("请输入有效的主机名或 IP 地址，可附加端口")
		}
		if !validProbePort(port) {
			return "", errors.New("端口必须为 1 到 65535")
		}
		return net.JoinHostPort(host, port), nil
	default:
		return "", errors.New("不支持此探测类型")
	}
}

func validProbeHost(host string) bool {
	if host == "" || strings.ContainsAny(host, "/?#@\\[]") || strings.IndexFunc(host, func(c rune) bool {
		return unicode.IsSpace(c) || unicode.IsControl(c)
	}) >= 0 {
		return false
	}
	if strings.ContainsAny(host, ":%") {
		_, err := netip.ParseAddr(host)
		return err == nil
	}
	return true
}

func validProbePort(port string) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0
}

func probeConnectionError(err error) string {
	var networkError net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkError) && networkError.Timeout()) {
		return "连接目标超时"
	}
	var dnsError *net.DNSError
	if errors.As(err, &dnsError) {
		return "无法解析目标域名"
	}
	return "无法连接目标或完成协议握手"
}
