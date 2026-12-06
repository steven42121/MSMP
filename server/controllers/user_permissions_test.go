package controllers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"MSMP/server/config"
	"MSMP/server/db"
	"MSMP/server/models"

	"github.com/glebarez/sqlite"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

func setupUserPermissionsDB(t *testing.T) []models.User {
	t.Helper()
	previousDB, previousConfig := db.DB, config.C
	testDB, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "users.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := testDB.AutoMigrate(&models.User{}); err != nil {
		t.Fatal(err)
	}
	db.DB = testDB
	config.C = &config.Config{JWT: config.JWTConfig{Secret: "user-permissions-test-secret", ExpireHour: 1}}
	t.Cleanup(func() {
		db.DB, config.C = previousDB, previousConfig
		if sqlDB, err := testDB.DB(); err == nil {
			sqlDB.Close()
		}
	})
	hash, err := bcrypt.GenerateFromPassword([]byte("original-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	users := []models.User{
		{TenantID: 1, Username: "admin", Role: "admin", PasswordHash: string(hash)},
		{TenantID: 1, Username: "member", Role: "member", PasswordHash: string(hash), MustChangePassword: true},
		{TenantID: 1, Username: "other", Role: "member", PasswordHash: string(hash)},
		{TenantID: 2, Username: "foreign", Role: "member", PasswordHash: string(hash)},
	}
	for i := range users {
		if err := testDB.Create(&users[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	return users
}

func requestAsUser(handler http.HandlerFunc, method, path, body string, user models.User) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	ctx := context.WithValue(req.Context(), ContextUserID, user.ID)
	ctx = context.WithValue(ctx, ContextTenantID, user.TenantID)
	ctx = context.WithValue(ctx, ContextUserRole, user.Role)
	rec := httptest.NewRecorder()
	handler(rec, req.WithContext(ctx))
	return rec
}

func userPath(user models.User) string {
	return "/api/users/" + strconv.FormatUint(uint64(user.ID), 10)
}

func TestUserManagementPermissions(t *testing.T) {
	users := setupUserPermissionsDB(t)
	admin, member, other, foreign := users[0], users[1], users[2], users[3]
	cases := []struct {
		name, method, path, body string
		actor                    models.User
		status                   int
	}{
		{"member cannot list users", "GET", "/api/users", "", member, 403},
		{"member cannot create admin", "POST", "/api/users", `{"username":"escalated","password":"password","role":"admin"}`, member, 403},
		{"member cannot inspect another user", "GET", userPath(other), "", member, 403},
		{"member cannot edit another user", "PUT", userPath(other), `{"role":"admin"}`, member, 403},
		{"member cannot delete another user", "DELETE", userPath(other), "", member, 403},
		{"member cannot promote self", "PUT", userPath(member), `{"role":"admin"}`, member, 403},
		{"member cannot change email", "PUT", userPath(member), `{"email":"","password":"changed-password","old_password":"original-password"}`, member, 403},
		{"member cannot delete self", "DELETE", userPath(member), "", member, 403},
		{"admin cannot read another tenant", "GET", userPath(foreign), "", admin, 404},
		{"admin cannot edit another tenant", "PUT", userPath(foreign), `{"role":"admin"}`, admin, 404},
		{"admin cannot delete another tenant", "DELETE", userPath(foreign), "", admin, 404},
		{"admin cannot move user to another tenant", "PUT", userPath(other), `{"tenant_id":2}`, admin, 400},
		{"admin cannot inject id on create", "POST", "/api/users", `{"id":100,"username":"injected","password":"password"}`, admin, 400},
		{"admin cannot create invalid role", "POST", "/api/users", `{"username":"invalid","password":"password","role":"owner"}`, admin, 400},
		{"admin cannot set invalid role", "PUT", userPath(other), `{"role":"owner"}`, admin, 400},
		{"detail path must match exactly", "PUT", userPath(other) + "/extra", `{"role":"admin"}`, admin, 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := UserDetailHandler
			if tc.path == "/api/users" {
				handler = UsersHandler
			}
			res := requestAsUser(handler, tc.method, tc.path, tc.body, tc.actor)
			if res.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", res.Code, tc.status, res.Body.String())
			}
		})
	}
	var count int64
	if err := db.DB.Model(&models.User{}).Count(&count).Error; err != nil || count != 4 {
		t.Fatalf("denied requests changed user count: %d, err=%v", count, err)
	}
	for _, original := range users {
		var current models.User
		if err := db.DB.First(&current, original.ID).Error; err != nil || current.Role != original.Role || current.TenantID != original.TenantID || current.PasswordHash != original.PasswordHash {
			t.Fatalf("denied request altered user %d: %+v, err=%v", original.ID, current, err)
		}
	}

	created := requestAsUser(UsersHandler, "POST", "/api/users", `{"username":"new-admin","password":"password","role":"admin"}`, admin)
	if created.Code != http.StatusCreated {
		t.Fatalf("admin create: %d %s", created.Code, created.Body.String())
	}
	var newUser models.User
	if err := json.Unmarshal(created.Body.Bytes(), &newUser); err != nil || newUser.TenantID != admin.TenantID || newUser.Role != "admin" {
		t.Fatalf("unexpected created user: %+v, err=%v", newUser, err)
	}
	updated := requestAsUser(UserDetailHandler, "PUT", userPath(other), `{"role":"admin","email":"admin@example.com","password":"reset-password"}`, admin)
	if updated.Code != http.StatusOK {
		t.Fatalf("admin update: %d %s", updated.Code, updated.Body.String())
	}
	var current models.User
	if err := db.DB.First(&current, other.ID).Error; err != nil || current.Role != "admin" || current.Email != "admin@example.com" || bcrypt.CompareHashAndPassword([]byte(current.PasswordHash), []byte("reset-password")) != nil {
		t.Fatalf("admin update not persisted correctly: %+v, err=%v", current, err)
	}
	deleted := requestAsUser(UserDetailHandler, "DELETE", userPath(other), "", admin)
	if deleted.Code != http.StatusOK || db.DB.First(&models.User{}, other.ID).Error == nil {
		t.Fatalf("admin delete failed: %d %s", deleted.Code, deleted.Body.String())
	}
}

func TestUserOwnPasswordRequiresCurrentPassword(t *testing.T) {
	users := setupUserPermissionsDB(t)
	for _, user := range users[:2] {
		t.Run(user.Role, func(t *testing.T) {
			for _, body := range []string{`{"password":"changed-password"}`, `{"password":"changed-password","old_password":"wrong-password"}`} {
				res := requestAsUser(UserDetailHandler, "PUT", userPath(user), body, user)
				if res.Code != http.StatusBadRequest {
					t.Fatalf("password changed without current password: %d %s", res.Code, res.Body.String())
				}
			}
			res := requestAsUser(UserDetailHandler, "PUT", userPath(user), `{"password":"changed-password","old_password":"original-password"}`, user)
			if res.Code != http.StatusOK {
				t.Fatalf("own password change: %d %s", res.Code, res.Body.String())
			}
			var current models.User
			if err := db.DB.First(&current, user.ID).Error; err != nil || current.MustChangePassword || bcrypt.CompareHashAndPassword([]byte(current.PasswordHash), []byte("changed-password")) != nil {
				t.Fatalf("password not updated correctly: %+v, err=%v", current, err)
			}
		})
	}
}

func TestRefreshTokenRequiresAuthenticationAndCurrentUser(t *testing.T) {
	users := setupUserPermissionsDB(t)
	user := users[0]
	claims := jwt.MapClaims{"user_id": user.ID, "tenant_id": user.TenantID, "role": "admin", "exp": time.Now().Add(time.Hour).Unix()}
	oldToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(config.C.JWT.Secret))
	if err != nil {
		t.Fatal(err)
	}
	handler := AuthMiddleware(http.HandlerFunc(RefreshTokenHandler))
	request := func(method, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/auth/refresh", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	for _, token := range []string{"", "invalid-token"} {
		if res := request("POST", token); res.Code != http.StatusUnauthorized {
			t.Fatalf("refresh accepted unauthenticated request: %d %s", res.Code, res.Body.String())
		}
	}
	if res := request("GET", oldToken); res.Code != http.StatusMethodNotAllowed {
		t.Fatalf("refresh accepted GET: %d", res.Code)
	}
	direct := httptest.NewRecorder()
	RefreshTokenHandler(direct, httptest.NewRequest("POST", "/api/auth/refresh", nil))
	if direct.Code != http.StatusUnauthorized {
		t.Fatalf("direct refresh without context: %d", direct.Code)
	}
	if err := db.DB.Model(&user).Updates(map[string]interface{}{"role": "member", "tenant_id": 9}).Error; err != nil {
		t.Fatal(err)
	}
	res := request("POST", oldToken)
	if res.Code != http.StatusOK {
		t.Fatalf("refresh failed: %d %s", res.Code, res.Body.String())
	}
	var response LoginResponse
	if err := json.Unmarshal(res.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	newToken, err := jwt.Parse(response.Token, func(token *jwt.Token) (interface{}, error) { return []byte(config.C.JWT.Secret), nil })
	if err != nil || !newToken.Valid {
		t.Fatalf("invalid refreshed token: %v", err)
	}
	newClaims := newToken.Claims.(jwt.MapClaims)
	if newClaims["role"] != "member" || newClaims["tenant_id"] != float64(9) || response.User.Role != "member" || response.User.TenantID != 9 {
		t.Fatalf("refresh retained stale authorization: claims=%v user=%+v", newClaims, response.User)
	}
	if err := db.DB.Delete(&user).Error; err != nil {
		t.Fatal(err)
	}
	if res := request("POST", oldToken); res.Code != http.StatusUnauthorized {
		t.Fatalf("refresh accepted deleted user: %d %s", res.Code, res.Body.String())
	}
}
