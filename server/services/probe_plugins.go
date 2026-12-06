package services

import (
	"context"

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
