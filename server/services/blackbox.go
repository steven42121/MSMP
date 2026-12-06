package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const maxBlackboxResponse = 1 << 20

// NormalizeBlackbox retains the target format expected by the configured exporter module.
// A bare DNS name, for example, must not be given the default HTTP scheme or TCP port.
func NormalizeBlackbox(target string, config map[string]string) (string, error) {
	if _, err := blackboxEndpoint(config); err != nil {
		return "", err
	}
	return blackboxTarget(target)
}

func blackboxTarget(target string) (string, error) {
	if !blackboxToken(target) {
		return "", errors.New("探测目标不能为空，也不能包含空白或控制字符")
	}
	if strings.Contains(target, "://") {
		return NormalizeProbeTarget(target, "http")
	}
	host, port, err := net.SplitHostPort(target)
	if err == nil {
		if validProbeHost(host) && validProbePort(port) {
			return target, nil
		}
	} else if validProbeHost(target) {
		return target, nil
	} else if strings.HasPrefix(target, "[") && strings.HasSuffix(target, "]") {
		addr, err := netip.ParseAddr(target[1 : len(target)-1])
		if err == nil && addr.Is6() {
			return target, nil
		}
	}
	return "", errors.New("请输入主机名、IP、主机加端口或 HTTP(S) 地址")
}

func blackboxToken(value string) bool {
	return value != "" && strings.IndexFunc(value, func(c rune) bool {
		return unicode.IsSpace(c) || unicode.IsControl(c)
	}) == -1
}

func blackboxEndpoint(config map[string]string) (*url.URL, error) {
	address := config["exporter_url"]
	u, err := url.Parse(address)
	if err != nil || !blackboxToken(address) || len(address) > 2048 ||
		(u.Scheme != "https" && u.Scheme != "http") || !validProbeHost(u.Hostname()) ||
		u.User != nil || strings.ContainsAny(address, "?#") || strings.HasSuffix(u.Host, ":") ||
		(u.Port() != "" && !validProbePort(u.Port())) {
		return nil, errors.New("Exporter 端点须为有效的 HTTP(S) 地址，不能包含账号、密码、查询参数或片段")
	}
	module := config["module"]
	if !blackboxToken(module) || len(module) > 256 {
		return nil, errors.New("请填写 Exporter 已配置的模块名称，最多 256 字节且不能包含空白或控制字符")
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/probe"
	}
	return u, nil
}

// RunBlackbox distinguishes an unavailable target from an untrustworthy exporter response.
func RunBlackbox(ctx context.Context, target string, timeoutSec int, config map[string]string) (ProbeResult, error) {
	endpoint, err := blackboxEndpoint(config)
	if err != nil {
		return ProbeResult{}, err
	}
	target, err = blackboxTarget(target)
	if err != nil {
		return ProbeResult{}, err
	}
	endpoint.RawQuery = url.Values{"target": {target}, "module": {config["module"]}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil || timeoutSec <= 0 {
		return ProbeResult{}, errors.New("Exporter 请求配置无效")
	}
	req.Header.Set("Accept", "text/plain; version=0.0.4")
	req.Header.Set("X-Prometheus-Scrape-Timeout-Seconds", strconv.Itoa(timeoutSec))
	client := &http.Client{
		Timeout: time.Duration(timeoutSec) * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ProbeResult{}, ctx.Err()
		}
		return ProbeResult{}, errors.New("无法连接 Blackbox Exporter 或请求超时")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ProbeResult{}, fmt.Errorf("Blackbox Exporter 返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBlackboxResponse+1))
	if err != nil || len(body) > maxBlackboxResponse {
		return ProbeResult{}, errors.New("Exporter 响应读取失败或超过 1 MiB")
	}
	up, err := blackboxSuccess(string(body))
	if err != nil {
		return ProbeResult{}, err
	}
	result := ProbeResult{Up: up, Latency: time.Since(start).Milliseconds()}
	if !up {
		result.Error = "Blackbox Exporter 报告目标探测失败"
	}
	return result, nil
}

// Blackbox Exporter normally emits a single unlabelled gauge. Also accept a single
// labelled series or an explicit scrape timestamp in Prometheus text format.
const blackboxLabel = `[a-zA-Z_][a-zA-Z0-9_]*[ \t]*=[ \t]*"(?:[^"\\]|\\["\\n])*"`

var blackboxSample = regexp.MustCompile(`^probe_success(?:\{[ \t]*(?:` + blackboxLabel +
	`(?:[ \t]*,[ \t]*` + blackboxLabel + `)*[ \t]*,?)?[ \t]*\})?[ \t]+([0-9.eE+-]+)(?:[ \t]+-?[0-9]+)?$`)

func blackboxSuccess(body string) (bool, error) {
	var found, up bool
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(line, "probe_success")
		if !ok || (rest != "" && !strings.ContainsRune("{ \t", rune(rest[0]))) {
			continue
		}
		match := blackboxSample.FindStringSubmatch(line)
		if found || match == nil {
			return false, errors.New("Exporter 返回了重复或格式无效的 probe_success 指标")
		}
		value, err := strconv.ParseFloat(match[1], 64)
		if err != nil || (value != 0 && value != 1) {
			return false, errors.New("Exporter 的 probe_success 指标必须为 0 或 1")
		}
		found, up = true, value == 1
	}
	if !found {
		return false, errors.New("Exporter 响应缺少 probe_success 指标")
	}
	return up, nil
}
