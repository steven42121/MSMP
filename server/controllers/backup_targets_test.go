package controllers

import (
	"net/http"
	"testing"

	"MSMP/server/db"
	"MSMP/server/models"
)

func TestBackupTargetsOnlyListActiveTenantVirtualizationBindings(t *testing.T) {
	setupProbeTestDB(t)
	if err := db.DB.AutoMigrate(&models.Host{}, &models.ChannelBinding{}); err != nil {
		t.Fatal(err)
	}
	hosts := []models.Host{
		{UUID: "pve-01", Hostname: "PVE 01", TenantID: 1},
		{UUID: "vc-foreign", Hostname: "VC", TenantID: 2},
		{UUID: "old-01", Hostname: "Removed", TenantID: 1},
	}
	if err := db.DB.Create(&hosts).Error; err != nil {
		t.Fatal(err)
	}
	bindings := []models.ChannelBinding{
		{HostID: hosts[0].ID, TenantID: 1, Type: "pve"},
		{HostID: hosts[0].ID, TenantID: 1, Type: "pve"},
		{HostID: hosts[0].ID, TenantID: 1, Type: "vsphere"},
		{HostID: hosts[0].ID, TenantID: 1, Type: "ssh"},
		{HostID: hosts[1].ID, TenantID: 2, Type: "vsphere"},
		{HostID: hosts[1].ID, TenantID: 1, Type: "pve"},
		{HostID: hosts[0].ID, TenantID: 1, Type: "vsphere"},
		{HostID: hosts[2].ID, TenantID: 1, Type: "vsphere"},
	}
	if err := db.DB.Create(&bindings).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Delete(&hosts[2]).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&bindings[2]).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Delete(&bindings[6]).Error; err != nil {
		t.Fatal(err)
	}
	response := requestProbe(BackupTargetsHandler, 1, http.MethodGet, "/api/backup-targets", "")
	got := readProbeResponse[[]backupTarget](t, response, http.StatusOK)
	if len(got) != 1 || got[0] != (backupTarget{HostUUID: hosts[0].UUID, Hostname: hosts[0].Hostname, Platform: "pve"}) {
		t.Fatalf("unexpected targets: %+v", got)
	}
	empty := readProbeResponse[[]backupTarget](t, requestProbe(BackupTargetsHandler, 3, http.MethodGet, "/api/backup-targets", ""), http.StatusOK)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("expected empty list for tenant without channels, got %#v", empty)
	}
}
