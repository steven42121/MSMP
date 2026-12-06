package plugins

import (
	"context"
	"testing"
)

func TestProbeRegistryRejectsConflictingAliasesAtomically(t *testing.T) {
	reg := NewRegistry()
	plugin := ProbePlugin{
		Metadata:        PluginMeta{Type: PluginTypeProbe, ID: "probe-http", ProbeType: "http"},
		NormalizeTarget: func(target string, _ map[string]string) (string, error) { return target, nil },
		Run:             func(context.Context, ProbeRequest) (ProbeResult, error) { return ProbeResult{Up: true}, nil },
	}
	if err := reg.RegisterProbe(plugin, "https"); err != nil {
		t.Fatal(err)
	}
	plugin.Metadata.ID = "probe-custom"
	plugin.Metadata.ProbeType = "custom"
	if err := reg.RegisterProbe(plugin, "fresh", "https"); err == nil {
		t.Fatal("duplicate alias accepted")
	}
	for _, key := range []string{"custom", "fresh"} {
		if _, exists := reg.GetProbe(key); exists {
			t.Errorf("partially registered %q", key)
		}
	}
	if len(reg.List()) != 1 {
		t.Fatal("failed registration changed catalogue")
	}
	alias, ok := reg.GetProbe("https")
	if !ok || alias.Metadata.ProbeType != "http" {
		t.Fatal("existing alias was overwritten")
	}
}
