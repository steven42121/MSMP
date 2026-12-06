// Package probecatalog loads declarative checks backed by existing exporters.
package probecatalog

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"MSMP/server/plugins"
	"MSMP/server/services"
)

//go:embed builtin/*.json
var builtin embed.FS

func Builtins() fs.FS {
	dir, err := fs.Sub(builtin, "builtin")
	if err != nil {
		panic(err)
	}
	return dir
}

type manifest struct {
	Version     int      `json:"version"`
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Driver      string   `json:"driver"`
	Module      string   `json:"module,omitempty"`
	Metric      string   `json:"metric,omitempty"`
	Equals      *float64 `json:"equals,omitempty"`
}

var (
	probeID    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,15}$`)
	moduleName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	metricName = regexp.MustCompile(`^[A-Za-z_:][A-Za-z0-9_:]*$`)
)

// Load registers each valid JSON document independently. FS entries are read in
// lexical order, so duplicate ID diagnostics are deterministic across nodes.
func Load(reg *plugins.Registry, dir fs.FS) []error {
	files, err := fs.ReadDir(dir, ".")
	if err != nil {
		return []error{err}
	}
	var problems []error
	for _, entry := range files {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if err := registerFile(reg, dir, entry.Name()); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", entry.Name(), err))
		}
	}
	return problems
}

func registerFile(reg *plugins.Registry, dir fs.FS, name string) error {
	file, err := dir.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	const maxSize = 16 << 10
	raw, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return err
	}
	if len(raw) > maxSize {
		return errors.New("manifest exceeds 16 KiB")
	}
	var m manifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return err
	}
	if dec.Decode(&struct{}{}) != io.EOF {
		return errors.New("expected one JSON object")
	}
	if m.Version != 1 || !probeID.MatchString(m.ID) {
		return errors.New("use version 1 and a lowercase probe ID of 1–16 letters, digits or hyphens starting with a letter")
	}
	if strings.TrimSpace(m.Name) == "" || utf8.RuneCountInString(m.Name) > 100 || strings.TrimSpace(m.Description) == "" || utf8.RuneCountInString(m.Description) > 500 {
		return errors.New("supply a display name (up to 100 characters) and description (up to 500 characters)")
	}
	meta := plugins.PluginMeta{ID: "probe-" + m.ID, ProbeType: m.ID, Type: plugins.PluginTypeProbe, Driver: m.Driver, Name: m.Name, Description: m.Description, ConfigFields: []plugins.ConfigField{}}
	switch m.Driver {
	case "blackbox":
		if !moduleName.MatchString(m.Module) || m.Metric != "" || m.Equals != nil {
			return errors.New("blackbox requires a module as its only driver setting")
		}
		base, ok := reg.GetProbe("blackbox")
		if !ok {
			return errors.New("Blackbox Exporter driver is unavailable")
		}
		for _, field := range base.Metadata.ConfigFields {
			if field.Key != "module" {
				meta.ConfigFields = append(meta.ConfigFields, field)
			}
		}
		config := func(cfg map[string]string) map[string]string {
			return map[string]string{"exporter_url": cfg["exporter_url"], "module": m.Module}
		}
		return reg.RegisterProbe(plugins.ProbePlugin{
			Metadata: meta,
			NormalizeTarget: func(target string, cfg map[string]string) (string, error) {
				return base.NormalizeTarget(target, config(cfg))
			},
			Run: func(ctx context.Context, req plugins.ProbeRequest) (plugins.ProbeResult, error) {
				req.Config = config(req.Config)
				return base.Run(ctx, req)
			},
		})
	case "prometheus_metric":
		if !metricName.MatchString(m.Metric) || m.Equals == nil || math.IsNaN(*m.Equals) || math.IsInf(*m.Equals, 0) || m.Module != "" {
			return errors.New("prometheus_metric requires a metric name and a finite equals value")
		}
		return reg.RegisterProbe(plugins.ProbePlugin{
			Metadata: meta,
			NormalizeTarget: func(target string, _ map[string]string) (string, error) {
				return services.NormalizeProbeTarget(target, "http")
			},
			Run: func(ctx context.Context, req plugins.ProbeRequest) (plugins.ProbeResult, error) {
				return probeMetric(ctx, req, m.Metric, *m.Equals)
			},
		})
	default:
		return fmt.Errorf("unknown driver %q", m.Driver)
	}
}
