package services

import (
	"context"
	"errors"
	"strconv"

	"MSMP/server/plugins"
)

// RegisterProbePlugins registers executable types and their catalogue entries together.
func RegisterProbePlugins(reg *plugins.Registry) {
	register := func(p plugins.ProbePlugin, aliases ...string) {
		if err := reg.RegisterProbe(p, aliases...); err != nil {
			panic(err)
		}
	}
	local := func(kind, name, description string, run func(context.Context, plugins.ProbeRequest) ProbeResult) plugins.ProbePlugin {
		return plugins.ProbePlugin{
			Metadata: plugins.PluginMeta{
				ID: "probe-" + kind, Type: plugins.PluginTypeProbe, ProbeType: kind,
				Name: name, Description: description, SupportsExpectedCode: kind == "http",
				ConfigFields: []plugins.ConfigField{},
			},
			NormalizeTarget: func(target string, _ map[string]string) (string, error) { return NormalizeProbeTarget(target, kind) },
			Run: func(ctx context.Context, r plugins.ProbeRequest) (plugins.ProbeResult, error) {
				return run(ctx, r), nil
			},
		}
	}
	register(local("http", "HTTP 探测", "HTTP/HTTPS 可用性与状态码探测", func(ctx context.Context, r plugins.ProbeRequest) ProbeResult {
		return ProbeHTTP(ctx, r.Target, r.TimeoutSec, r.ExpectedCode)
	}), "https")
	register(local("tcp", "TCP 探测", "TCP 端口连通性探测", func(ctx context.Context, r plugins.ProbeRequest) ProbeResult {
		return ProbeTCP(ctx, r.Target, r.TimeoutSec)
	}))
	register(local("ssl", "SSL 证书探测", "SSL 证书有效期探测", func(ctx context.Context, r plugins.ProbeRequest) ProbeResult {
		return ProbeSSL(ctx, r.Target, r.TimeoutSec)
	}))
	register(plugins.ProbePlugin{
		Metadata: plugins.PluginMeta{
			ID: "probe-cert-expiry", Type: plugins.PluginTypeProbe, ProbeType: "cert-expiry",
			Name: "证书到期预警", Description: "检查 TLS 证书剩余有效期，低于设定天数时判定异常。",
			ConfigFields: []plugins.ConfigField{
				{Key: "min_days", Label: "最少剩余天数", Type: "number", Required: true, Default: "30"},
			},
		},
		NormalizeTarget: func(target string, cfg map[string]string) (string, error) {
			if _, err := certificateMinDays(cfg); err != nil {
				return "", err
			}
			return NormalizeProbeTarget(target, "ssl")
		},
		Run: func(ctx context.Context, r plugins.ProbeRequest) (plugins.ProbeResult, error) {
			days, err := certificateMinDays(r.Config)
			if err != nil {
				return ProbeResult{}, err
			}
			return probeCertificate(ctx, r.Target, r.TimeoutSec, days), nil
		},
	})
	register(plugins.ProbePlugin{
		Metadata: plugins.PluginMeta{
			ID: "probe-blackbox", Type: plugins.PluginTypeProbe, ProbeType: "blackbox", Driver: "blackbox",
			Name: "Prometheus Blackbox Exporter", Description: "使用已部署的 Blackbox Exporter 执行 HTTP、TCP、DNS、ICMP 等模块。",
			ConfigFields: []plugins.ConfigField{
				{Key: "exporter_url", Label: "Exporter 探测端点", Type: "string", Required: true},
				{Key: "module", Label: "模块名称", Type: "string", Required: true, Default: "http_2xx"},
			},
		},
		NormalizeTarget: NormalizeBlackbox,
		Run: func(ctx context.Context, r plugins.ProbeRequest) (plugins.ProbeResult, error) {
			return RunBlackbox(ctx, r.Target, r.TimeoutSec, r.Config)
		},
	})
}

func certificateMinDays(cfg map[string]string) (int, error) {
	days, err := strconv.Atoi(cfg["min_days"])
	if err != nil || days < 1 || days > 365 {
		return 0, errors.New("最少剩余天数须为 1–365 的整数")
	}
	return days, nil
}
