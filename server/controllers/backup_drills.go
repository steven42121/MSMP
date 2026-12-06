package controllers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"MSMP/server/models"

	"gorm.io/gorm"
)

type backupDrillSummary struct {
	PolicyID    uint      `json:"-"`
	PerformedAt time.Time `json:"performed_at"`
	Result      string    `json:"result"`
}

func latestBackupDrills(conn *gorm.DB, tenantID uint, ids []uint) (map[uint]*backupDrillSummary, error) {
	var rows []backupDrillSummary
	err := conn.Model(&models.BackupRecoveryDrill{}).Select("policy_id, performed_at, result").
		Where("tenant_id = ? AND policy_id IN ?", tenantID, ids).
		Where(`NOT EXISTS (SELECT 1 FROM backup_recovery_drills newer
			WHERE newer.tenant_id = backup_recovery_drills.tenant_id AND newer.policy_id = backup_recovery_drills.policy_id
			AND (newer.performed_at > backup_recovery_drills.performed_at OR
			(newer.performed_at = backup_recovery_drills.performed_at AND newer.id > backup_recovery_drills.id)))`).
		Scan(&rows).Error
	result := make(map[uint]*backupDrillSummary, len(rows))
	for i := range rows {
		result[rows[i].PolicyID] = &rows[i]
	}
	return result, err
}

func backupRecoveryDrills(w http.ResponseWriter, r *http.Request, conn *gorm.DB, tenantID, policyID uint) {
	switch r.Method {
	case http.MethodGet:
		if _, err := loadBackupPolicy(conn, tenantID, policyID, false); err != nil {
			backupPolicyError(w, err)
			return
		}
		rows := make([]models.BackupRecoveryDrill, 0)
		if err := conn.Where("tenant_id = ? AND policy_id = ?", tenantID, policyID).
			Order("performed_at DESC, id DESC").Limit(30).Find(&rows).Error; err != nil {
			cronError(w, http.StatusInternalServerError, "无法读取恢复演练记录")
			return
		}
		writeJSON(w, http.StatusOK, rows)
	case http.MethodPost:
		var input struct {
			PerformedAt time.Time `json:"performed_at"`
			Result      string    `json:"result"`
			Evidence    string    `json:"evidence"`
		}
		err := json.NewDecoder(r.Body).Decode(&input)
		evidence := strings.TrimSpace(input.Evidence)
		if err != nil || input.PerformedAt.IsZero() || input.PerformedAt.After(time.Now()) ||
			(input.Result != "passed" && input.Result != "failed") || evidence == "" || utf8.RuneCountInString(evidence) > 2000 {
			cronError(w, http.StatusBadRequest, "请选择已完成的演练时间和有效结果，并填写 1–2000 字证据")
			return
		}
		row := models.BackupRecoveryDrill{TenantID: tenantID, PolicyID: policyID,
			PerformedAt: input.PerformedAt.UTC(), Result: input.Result, Evidence: evidence, CreatedBy: getUserID(r)}
		err = conn.Transaction(func(tx *gorm.DB) error {
			if _, err := loadBackupPolicy(tx, tenantID, policyID, true); err != nil {
				return err
			}
			return tx.Create(&row).Error
		})
		if err != nil {
			backupPolicyError(w, err)
			return
		}
		auditLog(tenantID, row.CreatedBy, "record_recovery_drill", fmt.Sprintf("backup_policy:%d", policyID), http.StatusCreated)
		writeJSON(w, http.StatusCreated, row)
	default:
		w.Header().Set("Allow", "GET, POST")
		cronError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
	}
}
