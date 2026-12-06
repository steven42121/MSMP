package controllers

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"MSMP/server/db"
	"MSMP/server/models"

	"golang.org/x/crypto/bcrypt"
)

func TenantsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		var tenants []models.Tenant
		db.DB.Find(&tenants)
		writeJSON(w, http.StatusOK, tenants)

	case http.MethodPost:
		var tenant models.Tenant
		if err := json.NewDecoder(r.Body).Decode(&tenant); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}
		if tenant.Name == "" || tenant.Slug == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name and slug required"})
			return
		}
		if err := db.DB.Create(&tenant).Error; err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "tenant already exists"})
			return
		}
		writeJSON(w, http.StatusCreated, tenant)

	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

type UserCreateRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Email    string `json:"email"`
	Role     string `json:"role"`
}

type UserUpdateRequest struct {
	Email       *string `json:"email"`
	Role        *string `json:"role"`
	Password    string  `json:"password"`
	OldPassword string  `json:"old_password"`
}

func UsersHandler(w http.ResponseWriter, r *http.Request) {
	if getRole(r) != "admin" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden: administrator role required"})
		return
	}
	tenantID := getTenantID(r)

	switch r.Method {
	case http.MethodGet:
		var users []models.User
		query := db.DB.Where("tenant_id = ?", tenantID)
		if keyword := r.URL.Query().Get("keyword"); keyword != "" {
			query = query.Where("username LIKE ?", "%"+keyword+"%")
		}
		query.Order("created_at DESC").Find(&users)
		writeJSON(w, http.StatusOK, users)

	case http.MethodPost:
		var req UserCreateRequest
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}
		if req.Username == "" || req.Password == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "username and password required"})
			return
		}
		if req.Role != "" && req.Role != "admin" && req.Role != "member" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "role must be admin or member"})
			return
		}

		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to hash password"})
			return
		}

		role := req.Role
		if role == "" {
			role = "member"
		}

		user := models.User{
			TenantID:     tenantID,
			Username:     req.Username,
			PasswordHash: string(hash),
			Email:        req.Email,
			Role:         role,
		}
		if err := db.DB.Create(&user).Error; err != nil {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "user already exists"})
			return
		}
		writeJSON(w, http.StatusCreated, user)

	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func UserDetailHandler(w http.ResponseWriter, r *http.Request) {
	tenantID := getTenantID(r)
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/users/"), "/")
	if len(parts) != 1 || parts[0] == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "user id required"})
		return
	}

	userID, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil || userID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid user id"})
		return
	}
	isSelf := uint64(getUserID(r)) == userID
	isAdmin := getRole(r) == "admin"
	if !isAdmin && (getRole(r) != "member" || !isSelf || (r.Method != http.MethodGet && r.Method != http.MethodPut)) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden: administrator role required"})
		return
	}

	var user models.User
	if err := db.DB.Where("id = ? AND tenant_id = ?", userID, tenantID).First(&user).Error; err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}

	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, user)
	case http.MethodPut:
		var req UserUpdateRequest
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}
		if !isAdmin && (req.Email != nil || req.Role != nil || req.Password == "") {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden: members may only change their own password"})
			return
		}
		if req.Role != nil && *req.Role != "admin" && *req.Role != "member" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "role must be admin or member"})
			return
		}
		updates := map[string]interface{}{}
		if req.Email != nil {
			updates["email"] = *req.Email
		}
		if req.Role != nil {
			updates["role"] = *req.Role
		}
		if req.Password != "" {
			if isSelf && (req.OldPassword == "" || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.OldPassword)) != nil) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "当前密码不正确"})
				return
			}
			hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to hash password"})
				return
			}
			updates["password_hash"] = string(hash)
			if isSelf {
				updates["must_change_password"] = false
			}
		}
		if len(updates) > 0 {
			if err := db.DB.Model(&user).Updates(updates).Error; err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to update user"})
				return
			}
		}
		db.DB.Where("id = ? AND tenant_id = ?", userID, tenantID).First(&user)
		writeJSON(w, http.StatusOK, user)
	case http.MethodDelete:
		if err := db.DB.Delete(&user).Error; err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to delete user"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"message": "deleted"})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}
