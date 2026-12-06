package controllers

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"time"

	"MSMP/server/config"
	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/plugins"

	"gorm.io/gorm"
)

// Keep backup evidence visible only to staff who can access the policy. Old
// resolved alerts remain available as history even if a policy was reconfigured.
func filterAlerts(query *gorm.DB, r *http.Request) *gorm.DB {
	allowBackup := getRole(r) == "admin"
	if allowBackup && r.URL.Query().Get("source") != "host" {
		policy := db.DB.Model(&models.BackupPolicy{}).Select("1").
			Where(`backup_policies.tenant_id = host_events.tenant_id AND backup_policies.id = host_events.backup_policy_id
				AND backup_policies.config_version = host_events.backup_version`)
		query = query.Where("(type IN ? OR (type = ? AND (resolved_at IS NOT NULL OR EXISTS (?))))",
			[]string{"alert", "error", "offline"}, "backup", policy)
	} else {
		query = query.Where("type IN ?", []string{"alert", "error", "offline"})
	}
	if r.URL.Query().Get("source") == "backup" {
		query = query.Where("type = ?", "backup")
	}
	return query
}

func AlertsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	tenantID := getTenantID(r)
	var events []models.HostEvent

	query := filterAlerts(db.DB.WithContext(r.Context()).Where("tenant_id = ?", tenantID), r)
	groupSQL, groupArgs, ok := hostGroupFilter(r)
	if !ok {
		cronError(w, http.StatusBadRequest, "主机分组无效")
		return
	}
	if groupSQL != "" {
		hosts := db.DB.Model(&models.Host{}).Select("id").Where("tenant_id = ?", tenantID).
			Where(groupSQL, groupArgs...)
		query = query.Where("host_id IN (?)", hosts)
	}

	if level := r.URL.Query().Get("level"); level != "" {
		query = query.Where("level = ?", level)
	}
	if hostID := r.URL.Query().Get("host_id"); hostID != "" {
		query = query.Where("host_id = ?", hostID)
	}
	if ack := r.URL.Query().Get("ack"); ack != "" {
		query = query.Where("acknowledged = ?", ack == "true")
		if ack == "false" {
			query = query.Where("resolved_at IS NULL")
		}
	}

	p := newPagination(r)
	p.count(query, &models.HostEvent{})

	if err := p.scope(query.Order("created_at DESC, id DESC")).Find(&events).Error; err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取告警"})
		return
	}
	p.write(w, events)
}

// evaluateMetricAlerts 根据告警规则生成告警事件（30 分钟内同消息不重复）
func evaluateMetricAlerts(host models.Host, sample models.MetricSample) {
	diskPercent := 0.0
	if sample.DiskTotal > 0 {
		diskPercent = float64(sample.DiskUsed) / float64(sample.DiskTotal) * 100
	}

	metricValues := map[string]float64{
		"cpu":  sample.CPUPercent,
		"mem":  sample.MemPercent,
		"disk": diskPercent,
	}

	var rules []models.AlertRule
	db.DB.Where("tenant_id = ? AND enabled = ?", host.TenantID, true).Find(&rules)

	now := time.Now()
	since := now.Add(-30 * time.Minute)

	for _, rule := range rules {
		value, ok := metricValues[rule.Metric]
		if !ok || !matchOperator(rule.Operator, value, rule.Threshold) {
			continue
		}

		message := rule.Metric + " " + rule.Operator + " " + strconv.FormatFloat(rule.Threshold, 'f', 1, 64)
		var count int64
		db.DB.Model(&models.HostEvent{}).
			Where("host_id = ? AND type = ? AND level = ? AND message = ? AND created_at > ?",
				host.ID, "alert", rule.Level, message, since).
			Count(&count)
		if count > 0 {
			continue
		}

		event := models.HostEvent{
			TenantID: host.TenantID,
			HostID:   host.ID,
			Type:     "alert",
			Level:    rule.Level,
			Message:  message,
		}
		db.DB.Create(&event)
		notifyAll(event, host)
	}
}

func matchOperator(op string, value, threshold float64) bool {
	switch op {
	case "gt":
		return value > threshold
	case "gte":
		return value >= threshold
	case "lt":
		return value < threshold
	case "lte":
		return value <= threshold
	}
	return false
}

// notifyAll 将事件分发到全部启用的通知插件实例；无启用实例时回退到既有 Webhook。
func notifyAll(event models.HostEvent, host models.Host) {
	title := "MSMP 告警"
	switch event.Type {
	case "escalation":
		title = "MSMP 告警升级"
	case "offline":
		title = "MSMP 主机离线"
	}
	n := plugins.Notification{
		Title:    title,
		Message:  event.Message,
		Level:    event.Level,
		Hostname: host.Hostname,
		HostUUID: host.UUID,
		Time:     time.Now().Format("2006-01-02 15:04:05"),
	}
	if DispatchNotifiers(event.TenantID, n) {
		return
	}
	notifyWebhook(event, host)
}

func notifyWebhook(event models.HostEvent, host models.Host) {
	url := GetSetting("notification.webhookurl")
	if url == "" {
		url = config.C.Notification.WebhookURL
	}
	if url == "" {
		return
	}
	payload, _ := json.Marshal(map[string]interface{}{
		"event":     event,
		"hostname":  host.Hostname,
		"host_uuid": host.UUID,
	})
	resp, err := http.Post(url, "application/json", bytes.NewReader(payload))
	if err != nil {
		log.Printf("webhook notify error: %v", err)
		return
	}
	defer resp.Body.Close()
}

// StartOfflineChecker 后台检测离线主机并生成事件
func StartOfflineChecker(defaultSec int) {
	if defaultSec <= 0 {
		defaultSec = 120
	}
	ticker := time.NewTicker(60 * time.Second)
	for range ticker.C {
		sec := defaultSec
		if v := GetSetting("agent.offlineaftersec"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				sec = n
			}
		}
		checkOfflineHosts(sec)
	}
}

func checkOfflineHosts(offlineAfterSec int) {
	threshold := time.Now().Add(-time.Duration(offlineAfterSec) * time.Second)
	var hosts []models.Host
	db.DB.Where("status = ? AND last_heartbeat < ?", "online", threshold).Find(&hosts)

	for _, host := range hosts {
		db.DB.Model(&host).Update("status", "offline")

		var count int64
		db.DB.Model(&models.HostEvent{}).
			Where("host_id = ? AND type = ? AND created_at > ?",
				host.ID, "offline", time.Now().Add(-time.Duration(offlineAfterSec)*time.Second)).
			Count(&count)
		if count == 0 {
			db.DB.Create(&models.HostEvent{
				TenantID: host.TenantID,
				HostID:   host.ID,
				Type:     "offline",
				Level:    "critical",
				Message:  "Host went offline",
			})
		}
	}
}
