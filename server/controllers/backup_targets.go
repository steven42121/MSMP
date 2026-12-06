package controllers

import (
	"net/http"

	"MSMP/server/db"
	"MSMP/server/models"
)

type backupTarget struct {
	HostUUID string `json:"host_uuid"`
	Hostname string `json:"hostname"`
	Platform string `json:"platform"`
}

// BackupTargetsHandler lists enabled virtualization channels without reading their credentials.
func BackupTargetsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "请使用 GET 查询备份探测目标"})
		return
	}
	targets := make([]backupTarget, 0)
	err := db.DB.WithContext(r.Context()).Model(&models.ChannelBinding{}).
		Select("DISTINCT hosts.uuid AS host_uuid, hosts.hostname AS hostname, channel_bindings.type AS platform").
		Joins("JOIN hosts ON hosts.id = channel_bindings.host_id AND hosts.tenant_id = channel_bindings.tenant_id AND hosts.deleted_at IS NULL").
		Where("channel_bindings.tenant_id = ? AND channel_bindings.enabled = ? AND channel_bindings.type IN ?", getTenantID(r), true, []string{"pve", "vsphere"}).
		Order("hostname, host_uuid, platform").Scan(&targets).Error
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法读取备份探测目标"})
		return
	}
	writeJSON(w, http.StatusOK, targets)
}
