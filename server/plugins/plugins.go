// Package plugins 提供 MSMP 通用插件框架。
// 通知和探测使用分类型的运行接口。探测目录也可由声明式清单扩展。
package plugins

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

type PluginType string

const (
	PluginTypeNotifier  PluginType = "notifier"
	PluginTypeCollector PluginType = "collector"
	PluginTypeProbe     PluginType = "probe"
)

// ConfigField 描述插件实例的一个配置字段，供前端动态渲染。
type ConfigField struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Type     string `json:"type"` // string | number | bool | secret | textarea
	Required bool   `json:"required"`
	Secret   bool   `json:"secret"`
	Default  string `json:"default,omitempty"`
}

// PluginMeta 是插件的静态元数据。
type PluginMeta struct {
	ID                   string        `json:"id"`
	Type                 PluginType    `json:"type"`
	Name                 string        `json:"name"`
	Description          string        `json:"description"`
	ConfigFields         []ConfigField `json:"config_fields"`
	Driver               string        `json:"driver,omitempty"`
	ProbeType            string        `json:"probe_type,omitempty"`
	SupportsExpectedCode bool          `json:"supports_expected_code,omitempty"`
}

// Notification 是发送给通知插件的一条事件消息。
type Notification struct {
	Title    string `json:"title"`
	Message  string `json:"message"`
	Level    string `json:"level"`
	Hostname string `json:"hostname"`
	HostUUID string `json:"host_uuid"`
	Time     string `json:"time"`
}

// NotifierPlugin 是通知渠道插件的运行接口。
type NotifierPlugin interface {
	Meta() PluginMeta
	Send(ctx context.Context, cfg map[string]string, n Notification) error
	Test(ctx context.Context, cfg map[string]string) error
}

// Registry 是分类型插件注册中心。
type Registry struct {
	mu        sync.RWMutex
	notifiers map[string]NotifierPlugin
	probes    map[string]ProbePlugin
	metas     []PluginMeta
}

func NewRegistry() *Registry {
	return &Registry{notifiers: map[string]NotifierPlugin{}, probes: map[string]ProbePlugin{}}
}

// RegisterNotifier 登记一个通知插件，并收录其元数据。
func (r *Registry) RegisterNotifier(p NotifierPlugin) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.notifiers[p.Meta().ID] = p
	r.metas = append(r.metas, p.Meta())
}

// RegisterMeta 登记一个仅用于展示的插件元数据（如 collector）。
func (r *Registry) RegisterMeta(m PluginMeta) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.metas = append(r.metas, m)
}

// List 返回全部已登记插件的元数据。
func (r *Registry) List() []PluginMeta {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]PluginMeta, len(r.metas))
	copy(out, r.metas)
	return out
}

// GetNotifier 返回指定 ID 的通知插件。
func (r *Registry) GetNotifier(id string) (NotifierPlugin, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.notifiers[id]
	return p, ok
}

// Meta 返回指定 ID 的插件元数据。
func (r *Registry) Meta(id string) (PluginMeta, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, m := range r.metas {
		if m.ID == id {
			return m, true
		}
	}
	return PluginMeta{}, false
}

// ProbePlugin binds the configuration exposed in the catalogue to the code that runs it.
// A nil Run error represents a completed check (including an unavailable target).
type ProbePlugin struct {
	Metadata        PluginMeta
	NormalizeTarget func(target string, config map[string]string) (string, error)
	Run             func(context.Context, ProbeRequest) (ProbeResult, error)
}

type ProbeRequest struct {
	Target       string
	Config       map[string]string
	TimeoutSec   int
	ExpectedCode int
}

type ProbeResult struct {
	Up      bool   `json:"up"`
	Latency int64  `json:"latency_ms"`
	Error   string `json:"error,omitempty"`
	Code    int    `json:"code,omitempty"`
	Issues  int    `json:"issues,omitempty"` // SSL: days until expiry
}

func (p ProbePlugin) Prepare(target string, input map[string]string) (string, map[string]string, error) {
	config := make(map[string]string, len(p.Metadata.ConfigFields))
	for _, f := range p.Metadata.ConfigFields {
		v, supplied := input[f.Key]
		if !supplied {
			v = f.Default
		}
		v = strings.TrimSpace(v)
		if f.Required && v == "" {
			return "", nil, fmt.Errorf("请填写%s", f.Label)
		}
		config[f.Key] = v
	}
	for k := range input {
		if _, ok := config[k]; !ok {
			return "", nil, fmt.Errorf("插件不支持配置项 %q", k)
		}
	}
	normalized, err := p.NormalizeTarget(target, config)
	return normalized, config, err
}

// RegisterProbe rejects ambiguous IDs and aliases before adding anything to the catalogue.
func (r *Registry) RegisterProbe(p ProbePlugin, aliases ...string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	m := p.Metadata
	if m.Type != PluginTypeProbe || m.ID == "" || p.NormalizeTarget == nil || p.Run == nil {
		return fmt.Errorf("invalid probe plugin %q", m.ID)
	}
	for _, existing := range r.metas {
		if existing.ID == m.ID {
			return fmt.Errorf("duplicate plugin ID %q", m.ID)
		}
	}
	keys := append([]string{m.ProbeType}, aliases...)
	seen := map[string]bool{}
	for _, k := range keys {
		if _, exists := r.probes[k]; exists || seen[k] || k == "" || len(k) > 16 {
			return fmt.Errorf("invalid or duplicate probe type %q", k)
		}
		seen[k] = true
	}
	for _, k := range keys {
		r.probes[k] = p
	}
	r.metas = append(r.metas, m)
	return nil
}

func (r *Registry) GetProbe(key string) (ProbePlugin, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.probes[key]
	return p, ok
}
