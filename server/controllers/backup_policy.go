package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/plugins"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const backupHistoryLimit = 30

var (
	errBackupPolicyInvalid = errors.New("备份策略无效")
	errBackupPolicyInUse   = errors.New("请先删除引用此备份策略的定时任务")
)

type backupPolicyInput struct {
	Name             *string         `json:"name"`
	HostUUID         *string         `json:"host_uuid"`
	Platform         *string         `json:"platform"`
	MaxAgeHours      *int            `json:"max_age_hours"`
	AlertEnabled     *bool           `json:"alert_enabled"`
	NotifyInstanceID json.RawMessage `json:"notify_instance_id"`
}

func decodeBackupPolicy(r *http.Request) (backupPolicyInput, error) {
	var input backupPolicyInput
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return backupPolicyInput{}, fmt.Errorf("%w：请求参数无效", errBackupPolicyInvalid)
	}
	return input, nil
}

// applyBackupPolicy validates config independently of the execution/report fields.
func applyBackupPolicy(tx *gorm.DB, policy *models.BackupPolicy, input backupPolicyInput) error {
	if input.Name != nil {
		policy.Name = strings.TrimSpace(*input.Name)
	}
	if policy.Name == "" || utf8.RuneCountInString(policy.Name) > 128 {
		return fmt.Errorf("%w：名称应为 1–128 个字符", errBackupPolicyInvalid)
	}
	if input.MaxAgeHours != nil {
		policy.MaxAgeHours = *input.MaxAgeHours
	}
	if policy.MaxAgeHours < 1 || policy.MaxAgeHours > 8760 {
		return fmt.Errorf("%w：时间窗口须为 1 到 8760 小时的整数", errBackupPolicyInvalid)
	}
	if input.AlertEnabled != nil {
		policy.AlertEnabled = *input.AlertEnabled
	}
	if input.HostUUID != nil {
		if policy.ID != 0 && policy.HostUUID != *input.HostUUID {
			return fmt.Errorf("%w：更换目标主机时，请新建策略", errBackupPolicyInvalid)
		}
		policy.HostUUID = *input.HostUUID
	}
	if input.Platform != nil {
		if policy.ID != 0 && policy.Platform != *input.Platform {
			return fmt.Errorf("%w：更换平台时，请新建策略", errBackupPolicyInvalid)
		}
		policy.Platform = *input.Platform
	}
	if policy.ID == 0 {
		if policy.HostUUID == "" || !backupPlatformValid(policy.Platform) {
			return fmt.Errorf("%w：请选择启用了虚拟化采集渠道的主机", errBackupPolicyInvalid)
		}
		var host models.Host
		err := tx.Select("id").Where("tenant_id = ? AND uuid = ?", policy.TenantID, policy.HostUUID).
			Where(`EXISTS (SELECT 1 FROM channel_bindings WHERE channel_bindings.host_id = hosts.id
				AND channel_bindings.tenant_id = hosts.tenant_id AND channel_bindings.type = ?
				AND channel_bindings.enabled = ? AND channel_bindings.deleted_at IS NULL)`, policy.Platform, true).
			First(&host).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w：请选择启用了虚拟化采集渠道的主机", errBackupPolicyInvalid)
		}
		if err != nil {
			return err
		}
		policy.HostID = host.ID
	}
	if input.NotifyInstanceID != nil {
		var id *uint
		if err := json.Unmarshal(input.NotifyInstanceID, &id); err != nil || (id != nil && *id == 0) {
			return fmt.Errorf("%w：通知渠道无效", errBackupPolicyInvalid)
		}
		if id != nil {
			var instance models.PluginInstance
			err := tx.Select("id").Where("tenant_id = ? AND id = ? AND type = ? AND enabled = ?",
				policy.TenantID, *id, plugins.PluginTypeNotifier, true).First(&instance).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%w：请选择本租户启用的通知渠道", errBackupPolicyInvalid)
			}
			if err != nil {
				return err
			}
		}
		policy.NotifyInstanceID = id
	}
	return nil
}

func backupPolicyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errBackupPolicyInvalid):
		cronError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, errBackupPolicyInUse), errors.Is(err, errBackupPolicyChanged):
		cronError(w, http.StatusConflict, err.Error())
	case errors.Is(err, gorm.ErrRecordNotFound):
		cronError(w, http.StatusNotFound, "备份策略不存在")
	default:
		cronError(w, http.StatusInternalServerError, "无法读取或保存备份策略")
	}
}

func BackupPoliciesHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	tenantID := getTenantID(r)
	conn := db.DB.WithContext(r.Context())
	switch r.Method {
	case http.MethodGet:
		policies := make([]models.BackupPolicy, 0)
		query := conn.Where("tenant_id = ?", tenantID)
		groupSQL, groupArgs, ok := hostGroupFilter(r)
		if !ok {
			cronError(w, http.StatusBadRequest, "主机分组无效")
			return
		}
		if groupSQL != "" {
			hosts := conn.Model(&models.Host{}).Select("id").Where("tenant_id = ?", tenantID).
				Where(groupSQL, groupArgs...)
			query = query.Where("host_id IN (?)", hosts)
		}
		if err := query.Order("id DESC").Find(&policies).Error; err != nil {
			backupPolicyError(w, err)
			return
		}
		views, err := backupPolicyViews(conn, tenantID, policies)
		if err != nil {
			backupPolicyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, views)
	case http.MethodPost:
		input, err := decodeBackupPolicy(r)
		if err != nil {
			backupPolicyError(w, err)
			return
		}
		policy := models.BackupPolicy{TenantID: tenantID, MaxAgeHours: 24, ConfigVersion: 1}
		if err := applyBackupPolicy(conn, &policy, input); err != nil {
			backupPolicyError(w, err)
			return
		}
		if err := conn.Create(&policy).Error; err != nil {
			backupPolicyError(w, err)
			return
		}
		auditLog(tenantID, getUserID(r), "create", fmt.Sprintf("backup_policy:%d", policy.ID), http.StatusCreated)
		writeJSON(w, http.StatusCreated, policy)
	default:
		w.Header().Set("Allow", "GET, POST")
		cronError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
	}
}

func loadBackupPolicy(conn *gorm.DB, tenantID, id uint, lock bool) (models.BackupPolicy, error) {
	var policy models.BackupPolicy
	if lock {
		conn = conn.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	err := conn.Where("tenant_id = ? AND id = ?", tenantID, id).First(&policy).Error
	return policy, err
}

func BackupPolicyHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	path := strings.TrimPrefix(r.URL.Path, "/api/backup-policies/")
	idText, suffix, _ := strings.Cut(path, "/")
	id, err := strconv.ParseUint(idText, 10, strconv.IntSize)
	if err != nil || id == 0 {
		cronError(w, http.StatusNotFound, "备份策略不存在")
		return
	}
	conn := db.DB.WithContext(r.Context())
	tenantID := getTenantID(r)
	switch suffix {
	case "history":
		backupPolicyHistory(w, r, conn, tenantID, uint(id))
		return
	case "run":
		backupPolicyRun(w, r, tenantID, uint(id))
		return
	case "drills":
		backupRecoveryDrills(w, r, conn, tenantID, uint(id))
		return
	case "":
	default:
		backupPolicyError(w, gorm.ErrRecordNotFound)
		return
	}
	resource := fmt.Sprintf("backup_policy:%d", id)
	switch r.Method {
	case http.MethodGet:
		policy, err := loadBackupPolicy(conn, tenantID, uint(id), false)
		if err != nil {
			backupPolicyError(w, err)
			return
		}
		views, err := backupPolicyViews(conn, tenantID, []models.BackupPolicy{policy})
		if err != nil {
			backupPolicyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, views[0])
	case http.MethodPut:
		input, err := decodeBackupPolicy(r)
		if err != nil {
			backupPolicyError(w, err)
			return
		}
		var policy models.BackupPolicy
		err = conn.Transaction(func(tx *gorm.DB) error {
			var err error
			policy, err = loadBackupPolicy(tx, tenantID, uint(id), true)
			if err != nil {
				return err
			}
			previous := policy
			if err := applyBackupPolicy(tx, &policy, input); err != nil {
				return err
			}
			if policy.MaxAgeHours != previous.MaxAgeHours {
				policy.LastStartedAt, policy.LastCheckedAt, policy.LastCounts = nil, nil, nil
				policy.LastStatus, policy.LastError = "", ""
				policy.ConfigVersion++
				policy.LastObservedAt = nil
			}
			// Explicitly include zero values after clearing config or freshness.
			return tx.Model(&policy).Select("Name", "MaxAgeHours", "AlertEnabled", "NotifyInstanceID",
				"ConfigVersion", "LastObservedAt", "LastStartedAt", "LastCheckedAt", "LastCounts",
				"LastStatus", "LastError").Updates(&policy).Error
		})
		if err != nil {
			backupPolicyError(w, err)
			return
		}
		auditLog(tenantID, getUserID(r), "update", resource, http.StatusOK)
		writeJSON(w, http.StatusOK, policy)
	case http.MethodDelete:
		err := conn.Transaction(func(tx *gorm.DB) error {
			policy, err := loadBackupPolicy(tx, tenantID, uint(id), true)
			if err != nil {
				return err
			}
			var count int64
			if err := tx.Model(&models.CronJob{}).Where("tenant_id = ? AND target_type = ? AND target_id = ?",
				tenantID, "backup", policy.ID).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return errBackupPolicyInUse
			}
			if err := tx.Where("tenant_id = ? AND policy_id = ?", tenantID, policy.ID).Delete(&models.BackupPolicyRun{}).Error; err != nil {
				return err
			}
			if err := tx.Where("tenant_id = ? AND policy_id = ?", tenantID, policy.ID).Delete(&models.BackupRecoveryDrill{}).Error; err != nil {
				return err
			}
			return tx.Delete(&policy).Error
		})
		if err != nil {
			backupPolicyError(w, err)
			return
		}
		auditLog(tenantID, getUserID(r), "delete", resource, http.StatusOK)
		writeJSON(w, http.StatusOK, map[string]string{"message": "deleted"})
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		cronError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
	}
}

func backupPolicyRun(w http.ResponseWriter, r *http.Request, tenantID, policyID uint) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		cronError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	policy, err := loadBackupPolicy(db.DB.WithContext(ctx), tenantID, policyID, false)
	if err != nil {
		backupPolicyError(w, err)
		return
	}

	started := time.Now().UTC()
	run, report := runBackupPolicy(ctx, policy, started, false)
	counts := backupHealthCounts(report)
	recordCtx, stop := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer stop()
	err = db.DB.WithContext(recordCtx).Transaction(func(tx *gorm.DB) error {
		return recordBackupPolicyRun(tx, policy, &run, report, counts, started, false)
	})
	if err != nil {
		backupPolicyError(w, err)
		return
	}
	auditLog(tenantID, getUserID(r), "backup_policy_run", fmt.Sprintf("backup_policy:%d", policyID), http.StatusCreated)
	writeJSON(w, http.StatusCreated, run)
}

func backupPolicyHistory(w http.ResponseWriter, r *http.Request, conn *gorm.DB, tenantID, policyID uint) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		cronError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	if _, err := loadBackupPolicy(conn, tenantID, policyID, false); err != nil {
		backupPolicyError(w, err)
		return
	}
	runs := make([]models.BackupPolicyRun, 0)
	err := conn.Where("tenant_id = ? AND policy_id = ?", tenantID, policyID).
		Order("checked_at DESC, id DESC").Limit(backupHistoryLimit).Find(&runs).Error
	if err != nil {
		backupPolicyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runs)
}
