package controllers

import (
	"testing"

	"MSMP/server/clustering"
	"MSMP/server/config"
	"MSMP/server/db"
	"MSMP/server/models"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func clusterTestDatabase(t *testing.T) {
	t.Helper()
	previous := db.DB
	testDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := testDB.AutoMigrate(&models.ClusterNode{}); err != nil {
		t.Fatal(err)
	}
	db.DB = testDB
	t.Cleanup(func() {
		db.DB = previous
		if sqlDB, err := testDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
}

func managedClusterState() *clustering.ClusterState {
	cfg := &config.Config{}
	cfg.Server.AdvertiseAddr = "http://node-2:8080"
	cfg.Server.Nodes = []string{"http://node-1:8080", "http://node-2:8080"}
	return clustering.NewClusterState(cfg)
}

func TestLoadClusterNodesDisabledAndDeletedLeader(t *testing.T) {
	clusterTestDatabase(t)
	state := managedClusterState()
	LoadClusterNodes(state)
	if state.Mode() != "cluster" || state.HasManagedNodes() {
		t.Fatal("empty database must preserve the initial static membership")
	}
	node := models.ClusterNode{Name: "leader", Address: "http://node-1:8080", Enabled: true}
	if err := db.DB.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	LoadClusterNodes(state)
	state.RegisterNode(node.Address, "leader")
	if state.IsLeader() {
		t.Fatal("node-2 should follow the enabled node-1")
	}
	if err := db.DB.Model(&node).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	LoadClusterNodes(state)
	state.RegisterNode(node.Address, "leader")
	if !state.IsLeader() || state.NodeAlive(node.Address) {
		t.Fatal("disabled node still participates in leader election")
	}
	if err := db.DB.Model(&node).Update("enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	LoadClusterNodes(state)
	state.RegisterNode(node.Address, "leader")
	if state.IsLeader() {
		t.Fatal("re-enabled node should participate in leader election")
	}
	if err := db.DB.Delete(&node).Error; err != nil {
		t.Fatal(err)
	}
	LoadClusterNodes(state)
	state.RegisterNode(node.Address, "leader")
	if !state.IsLeader() || state.Mode() != "standalone" || state.NodeAlive(node.Address) {
		t.Fatal("deleting the last database node did not clear managed membership")
	}
}

func TestLoadClusterNodesPreservesMembershipOnDatabaseError(t *testing.T) {
	clusterTestDatabase(t)
	state := managedClusterState()
	state.RefreshNodes([]string{"http://node-1:8080"})
	state.RegisterNode("http://node-1:8080", "leader")
	if err := db.DB.Migrator().DropTable(&models.ClusterNode{}); err != nil {
		t.Fatal(err)
	}
	LoadClusterNodes(state)
	if state.IsLeader() || state.Mode() != "cluster" {
		t.Fatal("database failure changed the current membership")
	}
}
