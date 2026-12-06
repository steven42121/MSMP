package controllers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"MSMP/server/db"
	"MSMP/server/models"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var errGroupNameUsed = errors.New("此分组名称已存在")

func hostGroupFilter(r *http.Request) (string, []any, bool) {
	switch raw := r.URL.Query().Get("group_id"); raw {
	case "":
		return "", nil, true
	case "ungrouped":
		return "group_id IS NULL", nil, true
	default:
		id, err := strconv.ParseUint(raw, 10, strconv.IntSize)
		return "group_id = ?", []any{id}, err == nil && id > 0
	}
}

func hostGroupError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		cronError(w, http.StatusNotFound, "主机或分组不存在")
	case errors.Is(err, errGroupNameUsed):
		cronError(w, http.StatusConflict, err.Error())
	default:
		cronError(w, http.StatusInternalServerError, "无法读取或保存主机分组")
	}
}

func requireGroupAdmin(w http.ResponseWriter, r *http.Request) bool {
	if getRole(r) != "admin" {
		cronError(w, http.StatusForbidden, "仅管理员可以管理主机分组")
		return false
	}
	return true
}

func readGroupName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var input struct {
		Name string `json:"name"`
	}
	if json.NewDecoder(r.Body).Decode(&input) == nil {
		name := strings.TrimSpace(input.Name)
		if name != "" && utf8.RuneCountInString(name) <= 80 {
			return name, true
		}
	}
	cronError(w, http.StatusBadRequest, "主机分组名称应为 1–80 个字符")
	return "", false
}

func HostGroupsHandler(w http.ResponseWriter, r *http.Request) {
	tenantID := getTenantID(r)
	conn := db.DB.WithContext(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		groups := make([]models.HostGroup, 0)
		if err := conn.Where("tenant_id = ?", tenantID).Order("name ASC, id ASC").Find(&groups).Error; err != nil {
			hostGroupError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, groups)
	case http.MethodPost:
		if !requireGroupAdmin(w, r) {
			return
		}
		name, ok := readGroupName(w, r)
		if !ok {
			return
		}
		group := models.HostGroup{TenantID: tenantID, Name: name}
		result := conn.Clauses(clause.OnConflict{DoNothing: true}).Create(&group)
		if result.Error != nil {
			hostGroupError(w, result.Error)
			return
		}
		if result.RowsAffected == 0 {
			hostGroupError(w, errGroupNameUsed)
			return
		}
		auditLog(tenantID, getUserID(r), "create", fmt.Sprintf("host_group:%d", group.ID), http.StatusCreated)
		writeJSON(w, http.StatusCreated, group)
	default:
		w.Header().Set("Allow", "GET, POST")
		cronError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
	}
}

func HostGroupHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	tenantID := getTenantID(r)
	conn := db.DB.WithContext(r.Context())
	path := strings.TrimPrefix(r.URL.Path, "/api/host-groups/")
	if path == "assign" {
		assignHostGroup(w, r, conn, tenantID)
		return
	}
	id, err := strconv.ParseUint(path, 10, strconv.IntSize)
	if err != nil || id == 0 {
		hostGroupError(w, gorm.ErrRecordNotFound)
		return
	}
	var group models.HostGroup
	if r.Method == http.MethodGet {
		if err := conn.Where("id = ? AND tenant_id = ?", id, tenantID).First(&group).Error; err != nil {
			hostGroupError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, group)
		return
	}
	if r.Method != http.MethodPut && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "GET, PUT, DELETE")
		cronError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	if !requireGroupAdmin(w, r) {
		return
	}
	action := "delete"
	var name string
	if r.Method == http.MethodPut {
		var ok bool
		name, ok = readGroupName(w, r)
		if !ok {
			return
		}
		action = "update"
	}
	err = conn.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ?", id, tenantID).First(&group).Error; err != nil {
			return err
		}
		if r.Method == http.MethodPut {
			var count int64
			if err := tx.Model(&models.HostGroup{}).
				Where("tenant_id = ? AND name = ? AND id <> ?", tenantID, name, id).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return errGroupNameUsed
			}
			group.Name = name
			return tx.Model(&group).Update("name", name).Error
		}
		if err := tx.Model(&models.Host{}).Unscoped().Where("tenant_id = ? AND group_id = ?", tenantID, id).
			UpdateColumn("group_id", nil).Error; err != nil {
			return err
		}
		return tx.Delete(&group).Error
	})
	if err != nil {
		hostGroupError(w, err)
		return
	}
	auditLog(tenantID, getUserID(r), action, fmt.Sprintf("host_group:%d", id), http.StatusOK)
	writeJSON(w, http.StatusOK, group)
}

func assignHostGroup(w http.ResponseWriter, r *http.Request, conn *gorm.DB, tenantID uint) {
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", "PUT")
		cronError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	if !requireGroupAdmin(w, r) {
		return
	}
	var input struct {
		HostIDs []uint          `json:"host_ids"`
		GroupID json.RawMessage `json:"group_id"`
	}
	var groupID *uint
	if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.HostIDs) == 0 || len(input.HostIDs) > 100 ||
		json.Unmarshal(input.GroupID, &groupID) != nil || (groupID != nil && *groupID == 0) {
		cronError(w, http.StatusBadRequest, "请选择有效分组和 1–100 台主机")
		return
	}
	ids := make([]uint, 0, len(input.HostIDs))
	seen := make(map[uint]bool)
	for _, id := range input.HostIDs {
		if id == 0 {
			cronError(w, http.StatusBadRequest, "主机 ID 无效")
			return
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	err := conn.Transaction(func(tx *gorm.DB) error {
		if groupID != nil {
			var group models.HostGroup
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("id = ? AND tenant_id = ?", *groupID, tenantID).First(&group).Error; err != nil {
				return err
			}
		}
		result := tx.Model(&models.Host{}).Where("tenant_id = ? AND id IN ?", tenantID, ids).
			Update("group_id", groupID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != int64(len(ids)) {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
	if err != nil {
		hostGroupError(w, err)
		return
	}
	auditLog(tenantID, getUserID(r), "assign", fmt.Sprintf("host_groups:%v", ids), http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]int{"updated": len(ids)})
}
