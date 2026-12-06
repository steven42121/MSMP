package controllers

import (
	"fmt"
	"net/http"
	"testing"

	"MSMP/server/db"
	"MSMP/server/models"
)

func TestHostGroupsScopeAndAssignAtomically(t *testing.T) {
	admin, _, _ := setupCronFlow(t)
	if err := db.DB.AutoMigrate(&models.Host{}, &models.HostEvent{}, &models.HostGroup{}, &models.AuditLog{}, &models.BackupPolicy{}); err != nil {
		t.Fatal(err)
	}
	member, foreign := admin, admin
	member.Role = "member"
	foreign.TenantID++
	hosts := []models.Host{
		{TenantID: admin.TenantID, UUID: "group-local", Hostname: "Local"},
		{TenantID: foreign.TenantID, UUID: "group-foreign", Hostname: "Foreign"},
	}
	if err := db.DB.Create(&hosts).Error; err != nil {
		t.Fatal(err)
	}
	listPath := "/api/host-groups"
	readProbeResponse[map[string]string](t, requestAsUser(HostGroupsHandler, "POST", listPath, `{"name":"生产"}`, member), http.StatusForbidden)
	group := readProbeResponse[models.HostGroup](t, requestAsUser(HostGroupsHandler, "POST", listPath, `{"name":"生产"}`, admin), http.StatusCreated)
	readProbeResponse[map[string]string](t, requestAsUser(HostGroupsHandler, "POST", listPath, `{"name":"生产"}`, admin), http.StatusConflict)
	if groups := readProbeResponse[[]models.HostGroup](t, requestAsUser(HostGroupsHandler, "GET", listPath, "", foreign), http.StatusOK); len(groups) != 0 {
		t.Fatalf("foreign tenant saw groups: %+v", groups)
	}
	detailPath := fmt.Sprintf("%s/%d", listPath, group.ID)
	readProbeResponse[map[string]string](t, requestAsUser(HostGroupHandler, "GET", detailPath, "", foreign), http.StatusNotFound)
	readProbeResponse[models.HostGroup](t, requestAsUser(HostGroupHandler, "GET", detailPath, "", member), http.StatusOK)
	assign := fmt.Sprintf(`{"group_id":%d,"host_ids":[%d,%d]}`, group.ID, hosts[0].ID, hosts[1].ID)
	readProbeResponse[map[string]string](t, requestAsUser(HostGroupHandler, "PUT", listPath+"/assign", assign, admin), http.StatusNotFound)
	filterPath := fmt.Sprintf("/api/hosts?group_id=%d", group.ID)
	type hostResponse struct {
		Data  []models.Host `json:"data"`
		Total int           `json:"total"`
	}
	if view := readProbeResponse[hostResponse](t, requestAsUser(HostsHandler, "GET", filterPath, "", admin), http.StatusOK); view.Total != 0 {
		t.Fatal("mixed-tenant assignment partially succeeded")
	}
	assign = fmt.Sprintf(`{"group_id":%d,"host_ids":[%d]}`, group.ID, hosts[0].ID)
	readProbeResponse[map[string]int](t, requestAsUser(HostGroupHandler, "PUT", listPath+"/assign", assign, admin), http.StatusOK)
	if view := readProbeResponse[hostResponse](t, requestAsUser(HostsHandler, "GET", filterPath, "", member), http.StatusOK); view.Total != 1 {
		t.Fatalf("member couldn't filter by group: %+v", view)
	}
	hostPath := "/api/hosts/" + hosts[0].UUID
	readProbeResponse[map[string]string](t, requestAsUser(HostDetailHandler, "GET", hostPath, "", foreign), http.StatusNotFound)
	view := readProbeResponse[models.Host](t, requestAsUser(HostDetailHandler, "GET", hostPath, "", member), http.StatusOK)
	if view.GroupID == nil || *view.GroupID != group.ID {
		t.Fatalf("group absent from host details: %+v", view)
	}
	if err := db.DB.Create(&models.HostEvent{TenantID: admin.TenantID, HostID: hosts[0].ID, Type: "alert", Level: "warning"}).Error; err != nil {
		t.Fatal(err)
	}
	events := readProbeResponse[struct{ Total int }](t, requestAsUser(AlertsHandler, "GET",
		fmt.Sprintf("/api/alerts?group_id=%d", group.ID), "", member), http.StatusOK)
	if events.Total != 1 {
		t.Fatalf("alert filtering didn't match host group: %+v", events)
	}
	readProbeResponse[models.HostGroup](t, requestAsUser(HostGroupHandler, "DELETE", detailPath, "", admin), http.StatusOK)
	view = readProbeResponse[models.Host](t, requestAsUser(HostDetailHandler, "GET", hostPath, "", member), http.StatusOK)
	if view.GroupID != nil {
		t.Fatal("deleting group did not clear host membership")
	}
}
