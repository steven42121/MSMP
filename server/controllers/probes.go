// Package controllers 提供可用性探测 API。
package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/plugins"
	"MSMP/server/services"

	"gorm.io/gorm"
)

const (
	defaultProbeTimeout = 10
	maxProbeTimeout     = 60
)

var (
	errProbeDisabled = errors.New("探测已停用")
	errProbeChanged  = errors.New("探测配置已变更，请重新运行")
)

type probeInput struct {
	Config       *models.ProbeConfig `json:"config"`
	Name         *string             `json:"name"`
	Target       *string             `json:"target"`
	Type         *string             `json:"type"`
	IntervalSec  *int                `json:"interval_sec"`
	TimeoutSec   *int                `json:"timeout_sec"`
	ExpectedCode *int                `json:"expected_code"`
	Enabled      *bool               `json:"enabled"`
	AlertEnabled *bool               `json:"alert_enabled"`
}

func parseProbeInput(r *http.Request) (probeInput, error) {
	var input probeInput
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 32<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return probeInput{}, errors.New("探测配置格式无效")
	}
	return input, nil
}

func (input probeInput) apply(probe *models.AvailProbe) (map[string]interface{}, error) {
	updates := make(map[string]interface{})
	if input.Name != nil {
		probe.Name = strings.TrimSpace(*input.Name)
		if probe.Name == "" || utf8.RuneCountInString(probe.Name) > 128 {
			return nil, errors.New("名称必须为 1 到 128 个字符")
		}
		updates["name"] = probe.Name
	}
	if input.Target != nil {
		probe.Target = strings.TrimSpace(*input.Target)
		if utf8.RuneCountInString(probe.Target) > 256 {
			return nil, errors.New("目标地址不能超过 256 个字符")
		}
		updates["target"] = probe.Target
	}
	if input.Type != nil {
		newType := strings.ToLower(strings.TrimSpace(*input.Type))
		if newType != probe.Type {
			probe.Config = nil
		}
		probe.Type = newType
		updates["type"] = probe.Type
	}
	plugin, registered := pluginReg.GetProbe(probe.Type)
	if input.Target != nil || input.Type != nil || input.Config != nil {
		if !registered {
			return nil, errors.New("不支持此探测类型")
		}
		if input.Config != nil {
			probe.Config = *input.Config
		}
		_, config, err := plugin.Prepare(probe.Target, probe.Config)
		if err != nil {
			return nil, err
		}
		probe.Config = config
		updates["config"] = probe.Config
	}
	if input.IntervalSec != nil {
		probe.IntervalSec = *input.IntervalSec
		if probe.IntervalSec < 1 {
			return nil, errors.New("探测间隔必须大于 0 秒")
		}
		updates["interval_sec"] = probe.IntervalSec
	}
	if input.TimeoutSec != nil {
		probe.TimeoutSec = *input.TimeoutSec
		if probe.TimeoutSec < 1 || probe.TimeoutSec > maxProbeTimeout {
			return nil, fmt.Errorf("超时必须为 1 到 %d 秒", maxProbeTimeout)
		}
		updates["timeout_sec"] = probe.TimeoutSec
	}
	if input.ExpectedCode != nil {
		probe.ExpectedCode = *input.ExpectedCode
		if probe.ExpectedCode != 0 && (probe.ExpectedCode < 100 || probe.ExpectedCode > 599) {
			return nil, errors.New("预期状态码必须为 100 到 599，或填 0 接受任意状态码")
		}
		updates["expected_code"] = probe.ExpectedCode
	}
	if registered && !plugin.Metadata.SupportsExpectedCode && probe.ExpectedCode != 0 {
		probe.ExpectedCode = 0
		updates["expected_code"] = 0
	}
	if input.Enabled != nil {
		probe.Enabled = *input.Enabled
		updates["enabled"] = probe.Enabled
	}
	if input.AlertEnabled != nil {
		probe.AlertEnabled = *input.AlertEnabled
		updates["alert_enabled"] = probe.AlertEnabled
	}
	return updates, nil
}

// ProbeTypesHandler exposes runnable metadata to all roles that can configure probes.
func ProbeTypesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	types := make([]plugins.PluginMeta, 0)
	for _, m := range pluginReg.List() {
		if m.Type == plugins.PluginTypeProbe && m.ProbeType != "" {
			types = append(types, m)
		}
	}
	writeJSON(w, http.StatusOK, types)
}

func probeExecutionChanged(a, b models.AvailProbe) bool {
	return a.Target != b.Target || a.Type != b.Type || a.ExpectedCode != b.ExpectedCode || a.TimeoutSec != b.TimeoutSec || !maps.Equal(a.Config, b.Config)
}

// Match the exact definition read by a runner or editor, including nullable legacy columns.
func withProbeDefinition(query *gorm.DB, probe models.AvailProbe) *gorm.DB {
	return query.Where("type = ? AND target = ? AND COALESCE(timeout_sec, 0) = ? AND COALESCE(expected_code, 0) = ?", probe.Type, probe.Target, probe.TimeoutSec, probe.ExpectedCode).
		Where("COALESCE(config, '') = COALESCE(?, '')", probe.Config)
}

// ProbesHandler GET /api/probes 列表，POST /api/probes 创建。
func ProbesHandler(w http.ResponseWriter, r *http.Request) {
	tenantID := getTenantID(r)
	query := db.DB.WithContext(r.Context())

	switch r.Method {
	case http.MethodGet:
		probes := make([]models.AvailProbe, 0)
		if err := query.Where("tenant_id = ?", tenantID).Order("created_at DESC").Find(&probes).Error; err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法加载探测列表"})
			return
		}
		writeJSON(w, http.StatusOK, probes)

	case http.MethodPost:
		input, err := parseProbeInput(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if input.Name == nil || input.Type == nil || input.Target == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请填写探测名称、类型和目标"})
			return
		}
		probe := models.AvailProbe{
			TenantID: tenantID, Enabled: true, IntervalSec: 60, TimeoutSec: defaultProbeTimeout,
		}
		if _, err := input.apply(&probe); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := query.Create(&probe).Error; err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法保存探测"})
			return
		}
		writeJSON(w, http.StatusCreated, probe)

	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func probeIDFromPath(path, suffix string) (uint, error) {
	id, found := strings.CutPrefix(path, "/api/probes/")
	if !found || !strings.HasSuffix(id, suffix) {
		return 0, errors.New("探测编号无效")
	}
	parsed, err := strconv.ParseUint(strings.TrimSuffix(id, suffix), 10, strconv.IntSize)
	if err != nil || parsed == 0 {
		return 0, errors.New("探测编号无效")
	}
	return uint(parsed), nil
}

// ProbeDetailHandler PUT/DELETE /api/probes/{id}。
func ProbeDetailHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodDelete {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	id, err := probeIDFromPath(r.URL.Path, "")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	tenantID := getTenantID(r)
	query := db.DB.WithContext(r.Context()).Where("id = ? AND tenant_id = ?", id, tenantID)
	var probe models.AvailProbe
	if err := query.Session(&gorm.Session{}).First(&probe).Error; err != nil {
		writeProbeFailure(w, err, "无法加载探测")
		return
	}

	if r.Method == http.MethodDelete {
		if err := query.Delete(&probe).Error; err != nil {
			writeProbeFailure(w, err, "无法删除探测")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"message": "deleted"})
		return
	}

	input, err := parseProbeInput(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	original := probe
	updates, err := input.apply(&probe)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	definitionChanged := probeExecutionChanged(original, probe)
	if definitionChanged {
		updates["last_status"] = ""
		updates["last_latency"] = 0
		updates["last_run_at"] = nil
		updates["last_error"] = ""
	}
	if definitionChanged || probe.Enabled != original.Enabled || probe.AlertEnabled != original.AlertEnabled {
		updates["alert_changed_at"] = time.Now().UTC()
		updates["alert_failures"] = 0
		updates["alert_down_since"] = nil
		updates["alert_observed_at"] = nil
	}
	result := withProbeDefinition(query.Model(&probe), original).
		Where("enabled = ? AND alert_enabled = ?", original.Enabled, original.AlertEnabled).Updates(updates)
	if result.Error != nil {
		writeProbeFailure(w, result.Error, "无法保存探测")
		return
	}
	if len(updates) > 0 && result.RowsAffected == 0 {
		writeProbeFailure(w, errProbeChanged, "无法保存探测")
		return
	}
	writeJSON(w, http.StatusOK, probe)
}

// ProbeRunHandler POST /api/probes/{id}/run 手动执行一次探测。
func ProbeRunHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	id, err := probeIDFromPath(r.URL.Path, "/run")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	// A valid probe can take up to 60s plus time to store and send its result.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(65 * time.Second))
	result, err := runAvailabilityProbe(r.Context(), getTenantID(r), id)
	if err != nil {
		writeProbeFailure(w, err, "无法执行探测")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"up":         result.Up,
		"latency_ms": result.Latency,
		"error":      result.Error,
		"code":       result.Code,
		"ssl_issues": result.Issues,
	})
}

type probeTargetError struct{ error }
type probeRuntimeError struct{ error }

func writeProbeFailure(w http.ResponseWriter, err error, fallback string) {
	var targetErr probeTargetError
	var runtimeErr probeRuntimeError
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "未找到探测"})
	case errors.Is(err, errProbeDisabled), errors.Is(err, errProbeChanged):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.As(err, &runtimeErr):
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
	case errors.As(err, &targetErr):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": fallback})
	}
}

// runAvailabilityProbe 执行同一租户内启用的探测并持久化结果，供手动运行和定时任务共用。
// 目标不可用是一次有效结果。配置、探测执行环境或持久化异常会返回错误。
func runAvailabilityProbe(ctx context.Context, tenantID, probeID uint) (services.ProbeResult, error) {
	var probe models.AvailProbe
	if err := db.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", probeID, tenantID).First(&probe).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return services.ProbeResult{}, fmt.Errorf("未找到探测: %w", err)
		}
		return services.ProbeResult{}, errors.New("无法读取探测配置")
	}
	if !probe.Enabled {
		return services.ProbeResult{}, errProbeDisabled
	}
	plugin, ok := pluginReg.GetProbe(probe.Type)
	if !ok {
		return services.ProbeResult{}, probeTargetError{errors.New("未找到此探测插件")}
	}
	target, config, err := plugin.Prepare(probe.Target, probe.Config)
	if err != nil {
		return services.ProbeResult{}, probeTargetError{err}
	}
	timeoutSec := probe.TimeoutSec
	if timeoutSec < 1 {
		timeoutSec = defaultProbeTimeout
	}
	timeoutSec = min(timeoutSec, maxProbeTimeout)
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	startedAt := time.Now().UTC()
	result, runErr := plugin.Run(runCtx, plugins.ProbeRequest{Target: target, Config: config, TimeoutSec: timeoutSec, ExpectedCode: probe.ExpectedCode})
	if err := ctx.Err(); err != nil {
		return services.ProbeResult{}, err
	}

	status := "down"
	if runErr != nil {
		status = "error"
		result.Error = runErr.Error()
	} else if result.Up {
		status = "up"
	}
	// An older run must not overwrite a newer result or one tied to a changed target.
	saved := withProbeDefinition(db.DB.WithContext(ctx).Model(&models.AvailProbe{}), probe).
		Where("id = ? AND tenant_id = ? AND enabled = ?", probeID, tenantID, true).
		Where("last_run_at IS NULL OR last_run_at <= ?", startedAt).
		Updates(map[string]interface{}{
			"last_status":  status,
			"last_latency": result.Latency,
			"last_run_at":  startedAt,
			"last_error":   result.Error,
		})
	if saved.Error != nil {
		return services.ProbeResult{}, errors.New("无法保存探测结果")
	}
	if saved.RowsAffected == 0 {
		return services.ProbeResult{}, errProbeChanged
	}
	if runErr != nil {
		return result, probeRuntimeError{runErr}
	}
	return result, nil
}
