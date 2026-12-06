package controllers

import (
	"encoding/base64"
	"net/http"
	"testing"

	"MSMP/server/config"
	"MSMP/server/db"
	"MSMP/server/models"
	"MSMP/server/services"
)

func TestNotifierInitiallyDisabledAndTestMethod(t *testing.T) {
	setupProbeTestDB(t)
	if err := db.DB.AutoMigrate(&models.PluginInstance{}); err != nil {
		t.Fatal(err)
	}
	initCollectors()
	oldService, oldErr := credService, credInitErr
	t.Cleanup(func() { credService, credInitErr = oldService, oldErr })
	var cfg config.Config
	cfg.Security.CredentialKey = base64.StdEncoding.EncodeToString(make([]byte, 32))
	credService, credInitErr = services.NewCredentialService(&cfg)
	if credInitErr != nil {
		t.Fatal(credInitErr)
	}

	res := requestProbe(PluginInstancesHandler, 1, http.MethodPost, "/api/plugins/instances", `{"plugin_id":"notify-webhook","enabled":false,"config":{"url":"https://example.invalid/private"}}`)
	data := readProbeResponse[struct {
		Enabled bool
		Config  map[string]string
	}](t, res, http.StatusCreated)
	if data.Enabled || data.Config["url"] != maskedSecret {
		t.Fatalf("unexpected response: %+v", data)
	}
	var instance models.PluginInstance
	if err := db.DB.First(&instance).Error; err != nil || instance.Enabled {
		t.Fatalf("disabled state did not persist: %v", err)
	}
	get := requestProbe(PluginInstanceTestHandler, 1, http.MethodGet, "/api/plugins/instances/1/test", "")
	if get.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET triggered a test: %d", get.Code)
	}
}
