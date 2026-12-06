package controllers

import (
	"encoding/json"
	"net/http"
	"time"

	"MSMP/server/config"
	"MSMP/server/db"
	"MSMP/server/models"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	TenantID uint   `json:"tenant_id"` // 可选，多租户登录时指定
}

type LoginResponse struct {
	Token              string    `json:"token"`
	User               UserInfo  `json:"user"`
	ExpireAt           time.Time `json:"expire_at"`
	MustChangePassword bool      `json:"must_change_password,omitempty"`
}

type UserInfo struct {
	ID       uint   `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	TenantID uint   `json:"tenant_id"`
}

func LoginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	// 登录失败锁定检查
	ip := getRemoteIP(r)
	maxAttempts := config.C.Security.MaxLoginAttempts
	lockoutSec := config.C.Security.LoginLockoutSec
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	if lockoutSec <= 0 {
		lockoutSec = 600
	}
	if checkLoginLockout(ip, maxAttempts, lockoutSec) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "登录尝试次数过多，请稍后再试"})
		return
	}
	// 速率限制
	rateLimit := config.C.Security.RateLimitPerMin
	if rateLimit > 0 && !CheckRateLimit(ip, rateLimit) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "请求过于频繁，请稍后再试"})
		return
	}

	var req LoginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	if req.Username == "" || req.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "username and password required"})
		return
	}

	var user models.User
	query := db.DB.Where("username = ?", req.Username)
	if req.TenantID > 0 {
		query = query.Where("tenant_id = ?", req.TenantID)
	}
	if err := query.First(&user).Error; err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		recordLoginFailure(ip, maxAttempts, lockoutSec)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}
	// 登录成功：清除锁定和速率限制
	ResetRateLimit(ip)
	clearLoginAttempts(ip)

	expireAt := time.Now().Add(time.Duration(config.C.JWT.ExpireHour) * time.Hour)

	claims := jwt.MapClaims{
		"user_id":   user.ID,
		"tenant_id": user.TenantID,
		"username":  user.Username,
		"role":      user.Role,
		"exp":       expireAt.Unix(),
		"iat":       time.Now().Unix(),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenStr, err := token.SignedString([]byte(config.C.JWT.Secret))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to generate token"})
		return
	}

	writeJSON(w, http.StatusOK, LoginResponse{
		Token: tokenStr,
		User: UserInfo{
			ID:       user.ID,
			Username: user.Username,
			Email:    user.Email,
			Role:     user.Role,
			TenantID: user.TenantID,
		},
		ExpireAt:           expireAt,
		MustChangePassword: user.MustChangePassword,
	})
}

func RefreshTokenHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	// 需要有效 JWT 才能刷新
	userID := getUserID(r)
	if userID == 0 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	var user models.User
	if err := db.DB.First(&user, userID).Error; err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "user not found"})
		return
	}

	expireAt := time.Now().Add(time.Duration(config.C.JWT.ExpireHour) * time.Hour)
	claims := jwt.MapClaims{
		"user_id":   user.ID,
		"tenant_id": user.TenantID,
		"username":  user.Username,
		"role":      user.Role,
		"exp":       expireAt.Unix(),
		"iat":       time.Now().Unix(),
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenStr, err := token.SignedString([]byte(config.C.JWT.Secret))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to generate token"})
		return
	}

	writeJSON(w, http.StatusOK, LoginResponse{
		Token: tokenStr,
		User: UserInfo{
			ID:       user.ID,
			Username: user.Username,
			Email:    user.Email,
			Role:     user.Role,
			TenantID: user.TenantID,
		},
		ExpireAt:           expireAt,
		MustChangePassword: user.MustChangePassword,
	})
}

// HealthHandler 健康检查
func HealthHandler(w http.ResponseWriter, r *http.Request) {
	sqlDB, err := db.DB.DB()
	dbStatus := "ok"
	if err != nil || sqlDB.Ping() != nil {
		dbStatus = "error"
	}
	resp := map[string]interface{}{
		"status": "running",
		"db":     dbStatus,
	}
	// 附加运行信息（用于更新门禁判断新版本是否生效）
	if v := getBuildVersion(); v != "" {
		resp["version"] = v
	}
	if u := getUptimeSeconds(); u >= 0 {
		resp["uptime_sec"] = u
	}
	writeJSON(w, http.StatusOK, resp)
}

// ReadinessHandler Kubernetes readiness probe：DB 可用才接收流量。
func ReadinessHandler(w http.ResponseWriter, r *http.Request) {
	sqlDB, err := db.DB.DB()
	if err != nil || sqlDB.Ping() != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not ready", "reason": "database unreachable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}
