package clustering

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"MSMP/server/config"
)

func TestProbeCatalogPeerDigestExpires(t *testing.T) {
	state := makeState("http://node-a", []string{"http://node-b", "http://node-c"})
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	state.SetProbeCatalogDigest(strings.Repeat("a", 64))
	state.rememberCatalog("http://node-b", strings.Repeat("b", 64), now)
	state.rememberCatalog("http://node-c", "invalid", now)
	nodes := state.ProbeCatalogNodes(now)
	if len(nodes) != 3 || !nodes[0].Local || nodes[0].Digest == nodes[1].Digest ||
		nodes[1].Digest == "" || nodes[2].Digest != "" {
		t.Fatalf("unexpected catalogue observations: %+v", nodes)
	}
	if got := state.ProbeCatalogNodes(now.Add(deadThreshold)); got[1].Digest != "" {
		t.Fatalf("stale node still reported a digest: %+v", got[1])
	}
}

func makeState(advertise string, nodes []string) *ClusterState {
	cfg := &config.Config{}
	cfg.Server.Addr = ":8080"
	cfg.Server.AdvertiseAddr = advertise
	cfg.Server.Nodes = nodes
	return NewClusterState(cfg)
}

func TestNodeAddressesAreNormalized(t *testing.T) {
	nodes := []string{" http://node-1:8080/ ", "http://node-1:8080", "", "http://node-2:8080/"}
	s := makeState(" http://node-1:8080/ ", nodes)
	s.RegisterNode("http://node-1:8080/", "self")
	s.RegisterNode("http://node-2:8080/", "other")
	if !s.IsLeader() || s.LeaderAddress() != "http://node-1:8080" {
		t.Fatalf("normalized self address must remain the leader, got %q", s.LeaderAddress())
	}
	if got := len(s.KnownNodes()); got != 2 {
		t.Fatalf("known nodes = %v, want two distinct addresses", s.KnownNodes())
	}
	// Refreshing the caller's config slice must not mutate the state.
	nodes[0] = "http://changed"
	if s.KnownNodes()[0] != "http://node-1:8080" {
		t.Fatal("state aliases the configuration nodes slice")
	}
}

func TestRefreshRemovesOldLeader(t *testing.T) {
	s := makeState("http://node-2:8080", []string{"http://node-1:8080", "http://node-2:8080"})
	s.RegisterNode("http://node-1:8080", "old-leader")
	if s.IsLeader() {
		t.Fatal("node-2 should initially be a follower")
	}
	s.RefreshNodes(nil)
	// A deleted or disabled node may still be sending heartbeats.
	s.RegisterNode("http://node-1:8080/", "old-leader")
	if !s.IsLeader() || s.Mode() != "standalone" || s.NodeAlive("http://node-1:8080") {
		t.Fatal("removed node still participates in membership")
	}
	if !s.HasManagedNodes() {
		t.Fatal("empty managed membership must still override startup configuration")
	}
}

func TestPublishInfoDuringMembershipChanges(t *testing.T) {
	s := makeState("http://node-2:8080", []string{"http://node-1:8080", "http://node-2:8080"})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		var workers sync.WaitGroup
		workers.Add(2)
		go func() {
			defer workers.Done()
			for i := 0; i < 100; i++ {
				s.RefreshNodes([]string{"http://node-1:8080"})
				s.RegisterNode("http://node-1:8080", "other")
				s.RefreshNodes(nil)
			}
		}()
		go func() {
			defer workers.Done()
			for i := 0; i < 100; i++ {
				_ = s.Mode()
				w := httptest.NewRecorder()
				s.PublishInfo(w)
				var info map[string]interface{}
				if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
					t.Errorf("invalid cluster info: %v", err)
					return
				}
			}
		}()
		workers.Wait()
	}()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("cluster info deadlocked while membership was being refreshed")
	}
}

// TestLeaderElection 验证多节点下按通告地址字典序选举唯一 leader。
func TestLeaderElection(t *testing.T) {
	addrs := []string{"http://node-1:8080", "http://node-2:8080", "http://node-3:8080"}
	states := make([]*ClusterState, 0, len(addrs))
	for _, a := range addrs {
		states = append(states, makeState(a, addrs))
	}

	// 模拟节点间心跳互认
	for i, s := range states {
		for j, a := range addrs {
			if i != j {
				s.RegisterNode(a, "node-"+string(rune('1'+j)))
			}
		}
	}

	// node-1 地址字典序最小，应成为 leader
	if !states[0].IsLeader() {
		t.Fatalf("node-1 should be leader")
	}
	if states[1].IsLeader() {
		t.Fatalf("node-2 should not be leader")
	}
	if states[2].IsLeader() {
		t.Fatalf("node-3 should not be leader")
	}
	if got := states[0].LeaderAddress(); got != "http://node-1:8080" {
		t.Fatalf("leader address = %q, want node-1", got)
	}
}

// TestAdvertiseAddrFallback 验证未配置 advertise_addr 时回退监听地址。
func TestAdvertiseAddrFallback(t *testing.T) {
	cfg := &config.Config{}
	cfg.Server.Addr = ":8080"
	cfg.Server.Nodes = []string{}
	s := NewClusterState(cfg)
	if s.myAddress != ":8080" {
		t.Fatalf("myAddress = %q, want :8080 fallback", s.myAddress)
	}
}
