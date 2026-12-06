package controllers

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/services"
)

var (
	errBackupChannelMissing = errors.New("主机未启用所选平台的采集渠道")
	errBackupChannelLookup  = errors.New("无法读取主机渠道配置")
	errBackupProbeTimeout   = errors.New("备份探测超时，请检查平台和存储连接")
	errBackupUpstream       = errors.New("无法读取平台备份证据，请检查连接、凭据与清单读取权限")
)

func backupPlatformValid(platform string) bool {
	return platform == "pve" || platform == "vsphere"
}

// BackupProbeHandler inspects evidence using an enabled channel on this host.
func BackupProbeHandler(w http.ResponseWriter, r *http.Request, host *models.Host, tenantID uint) {
	w.Header().Set("Cache-Control", "no-store")
	if getRole(r) != "admin" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "仅管理员可探测虚拟化备份"})
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "请使用 GET 读取备份证据"})
		return
	}
	platform := r.URL.Query().Get("platform")
	if !backupPlatformValid(platform) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "平台须为 pve 或 vsphere"})
		return
	}
	hours := 24
	if r.URL.Query().Has("max_age_hours") {
		var err error
		hours, err = strconv.Atoi(r.URL.Query().Get("max_age_hours"))
		if err != nil || hours < 1 || hours > 8760 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "时间窗口须为 1 到 8760 小时的整数"})
			return
		}
	}
	report, err := readBackupEvidence(r.Context(), tenantID, host.ID, platform, hours)
	if err != nil {
		status := http.StatusBadGateway
		switch err {
		case errBackupProbeTimeout:
			status = http.StatusGatewayTimeout
		case errBackupChannelMissing:
			status = http.StatusBadRequest
		case errBackupChannelLookup:
			status = http.StatusInternalServerError
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	auditLog(tenantID, getUserID(r), "backup_probe", "host:"+host.Hostname, http.StatusOK)
	writeJSON(w, http.StatusOK, report)
}

func readBackupEvidence(ctx context.Context, tenantID, hostID uint, platform string, hours int) (services.BackupProbeReport, error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	var report services.BackupProbeReport
	var count int64
	err := db.DB.WithContext(ctx).Model(&models.ChannelBinding{}).
		Where("host_id = ? AND tenant_id = ? AND type = ? AND enabled = ?", hostID, tenantID, platform, true).
		Where("EXISTS (SELECT 1 FROM hosts WHERE hosts.id = channel_bindings.host_id AND hosts.tenant_id = channel_bindings.tenant_id AND hosts.deleted_at IS NULL)").
		Count(&count).Error
	if ctx.Err() == context.DeadlineExceeded {
		return report, errBackupProbeTimeout
	}
	if err != nil {
		return report, errBackupChannelLookup
	}
	if count == 0 {
		return report, errBackupChannelMissing
	}

	if platform == "pve" {
		var client *services.PVEClient
		client, _, err = connectPVE(ctx, tenantID, hostID)
		if err == nil {
			report, err = client.ProbeBackups(ctx, hours)
		}
	} else {
		var manager *services.VSphereManager
		manager, err = services.ConnectVSphere(ctx, tenantID, hostID)
		if err == nil {
			defer func() {
				logoutCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
				defer stop()
				manager.Close(logoutCtx)
			}()
			report, err = manager.ProbeBackups(ctx, hours)
		}
	}
	if ctx.Err() == context.DeadlineExceeded {
		return report, errBackupProbeTimeout
	}
	if err != nil {
		return report, errBackupUpstream
	}
	return report, nil
}
