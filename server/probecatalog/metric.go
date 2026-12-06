package probecatalog

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"MSMP/server/plugins"
)

var metricsClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Read a single unlabelled sample. Labelled series need an explicit aggregation
// policy and must never silently supply the health of an arbitrary instance.
func scalarSample(r io.Reader, metric string) (float64, error) {
	const maxScrape = 8 << 20
	limited := &io.LimitedReader{R: r, N: maxScrape + 1}
	s := bufio.NewScanner(limited)
	s.Buffer(make([]byte, 4096), 256<<10)
	var value float64
	var found bool
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if !strings.HasPrefix(line, metric) {
			continue
		}
		fields := strings.Fields(line)
		if fields[0] != metric && fields[0] != metric+"{}" {
			continue
		}
		if found || (len(fields) != 2 && len(fields) != 3) {
			return 0, errors.New("指标重复或格式无效")
		}
		if len(fields) == 3 {
			if _, err := strconv.ParseInt(fields[2], 10, 64); err != nil {
				return 0, errors.New("指标时间戳格式无效")
			}
		}
		v, err := strconv.ParseFloat(fields[1], 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, errors.New("指标值无效")
		}
		value, found = v, true
	}
	if limited.N == 0 || s.Err() != nil {
		return 0, errors.New("无法完整读取 Exporter 指标（上限 8 MiB）")
	}
	if !found {
		return 0, fmt.Errorf("Exporter 缺少无标签指标 %s", metric)
	}
	return value, nil
}

func probeMetric(ctx context.Context, req plugins.ProbeRequest, metric string, expected float64) (plugins.ProbeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(req.TimeoutSec)*time.Second)
	defer cancel()
	start := time.Now()
	get, err := http.NewRequestWithContext(ctx, http.MethodGet, req.Target, nil)
	if err != nil {
		return plugins.ProbeResult{}, errors.New("Exporter 地址无效")
	}
	get.Header.Set("Accept", "text/plain; version=0.0.4")
	resp, err := metricsClient.Do(get)
	if err != nil {
		return plugins.ProbeResult{}, errors.New("无法连接 Exporter，请检查地址、TLS 和超时设置")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return plugins.ProbeResult{}, fmt.Errorf("Exporter 返回 HTTP %d", resp.StatusCode)
	}
	value, err := scalarSample(resp.Body, metric)
	if err != nil {
		return plugins.ProbeResult{}, err
	}
	result := plugins.ProbeResult{Up: value == expected, Latency: time.Since(start).Milliseconds()}
	if !result.Up {
		result.Error = fmt.Sprintf("%s = %g，预期 %g", metric, value, expected)
	}
	return result, nil
}
