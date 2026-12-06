package clustering

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"MSMP/server/config"

	"github.com/google/uuid"
)

const (
	heartbeatInterval = 10 * time.Second
	deadThreshold     = 30 * time.Second // 3 × heartbeatInterval
)

type NodeInfo struct {
	Address    string    `json:"address"`
	NodeID     string    `json:"node_id"`
	Alive      bool      `json:"alive"`
	LastPingAt time.Time `json:"last_ping_at"`
	FailCount  int       `json:"-"`
}

type ClusterState struct {
	mu            sync.RWMutex
	myAddress     string
	myNodeID      string
	nodes         map[string]*NodeInfo
	knownNodes    []string
	initializing  bool
	managedNodes  bool
	catalogDigest string
	peerCatalogs  map[string]catalogObservation
}

type catalogObservation struct {
	Digest string
	SeenAt time.Time
}

type ProbeCatalogNode struct {
	Address string `json:"address"`
	Digest  string `json:"digest,omitempty"`
	Local   bool   `json:"local,omitempty"`
}

func NewClusterState(cfg *config.Config) *ClusterState {
	nodeID := cfg.Server.NodeID
	if nodeID == "" {
		nodeID = "node-" + uuid.New().String()[:8]
	}
	// 集群内通告地址：优先 advertise_addr，否则回退监听地址。
	myAddress := trimSlash(cfg.Server.AdvertiseAddr)
	if myAddress == "" {
		myAddress = trimSlash(cfg.Server.Addr)
	}
	cs := &ClusterState{
		myAddress:    myAddress,
		myNodeID:     nodeID,
		nodes:        make(map[string]*NodeInfo),
		peerCatalogs: make(map[string]catalogObservation),
		knownNodes:   normalizeNodes(cfg.Server.Nodes),
	}
	// 将本机加入节点列表（如果不已经在列表中）
	if !contains(cs.knownNodes, cs.myAddress) {
		cs.knownNodes = append(cs.knownNodes, cs.myAddress)
	}
	cs.initializing = true
	log.Printf("[cluster] initialized: my_address=%s, nodes=%v", cs.myAddress, cs.knownNodes)
	return cs
}

func contains(list []string, target string) bool {
	for _, s := range list {
		if trimSlash(s) == trimSlash(target) {
			return true
		}
	}
	return false
}

// trimSlash 去除地址尾部斜杠。
func trimSlash(s string) string {
	return strings.TrimRight(strings.TrimSpace(s), "/")
}

func normalizeNodes(nodes []string) []string {
	normalized := make([]string, 0, len(nodes))
	for _, node := range nodes {
		if addr := trimSlash(node); addr != "" && !contains(normalized, addr) {
			normalized = append(normalized, addr)
		}
	}
	return normalized
}

// RegisterNode 收到心跳时更新节点状态。
func (c *ClusterState) RegisterNode(address, nodeID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	addr := trimSlash(address)
	// Only configured nodes participate; a removed node's next heartbeat must
	// not reintroduce it into the election.
	if addr == "" || !contains(c.knownNodes, addr) {
		return
	}
	now := time.Now()
	if existing, ok := c.nodes[addr]; ok {
		existing.Alive = true
		existing.LastPingAt = now
		existing.NodeID = nodeID
		existing.FailCount = 0
	} else {
		c.nodes[addr] = &NodeInfo{
			Address:    addr,
			NodeID:     nodeID,
			Alive:      true,
			LastPingAt: now,
		}
	}
	log.Printf("[cluster] node registered: %s (id=%s)", addr, nodeID)
}

// RefreshNodes 更新已知节点列表（配置/数据库驱动）。
func (c *ClusterState) RefreshNodes(nodes []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.knownNodes = normalizeNodes(nodes)
	if !contains(c.knownNodes, c.myAddress) {
		c.knownNodes = append(c.knownNodes, c.myAddress)
	}
	c.managedNodes = true
	for addr := range c.nodes {
		if !contains(c.knownNodes, addr) {
			delete(c.nodes, addr)
		}
	}
	for addr := range c.peerCatalogs {
		if !contains(c.knownNodes, addr) {
			delete(c.peerCatalogs, addr)
		}
	}
}

// HasManagedNodes reports whether database configuration has replaced the
// startup list, including a subsequently emptied database list.
func (c *ClusterState) HasManagedNodes() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.managedNodes
}

// KnownNodes 返回当前已知节点列表（含本机）。
func (c *ClusterState) KnownNodes() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]string(nil), c.knownNodes...)
}

// NodeAlive 返回指定节点当前是否存活。
func (c *ClusterState) NodeAlive(address string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if trimSlash(address) == trimSlash(c.myAddress) {
		return true
	}
	n, ok := c.nodes[trimSlash(address)]
	return ok && n.Alive
}

// DeregisterDeadNodes 移除超时未收到心跳的节点。
func (c *ClusterState) DeregisterDeadNodes() {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for addr, node := range c.nodes {
		if now.Sub(node.LastPingAt) > deadThreshold && addr != c.myAddress {
			log.Printf("[cluster] node marked unreachable: %s", addr)
			node.Alive = false
		}
	}
}

// getHealthyNodes 返回存活节点地址列表（含本机），调用方需持锁。
func (c *ClusterState) getHealthyNodes() []string {
	healthy := make([]string, 0, len(c.nodes)+1)
	for addr, node := range c.nodes {
		if node.Alive {
			healthy = append(healthy, addr)
		}
	}
	if !contains(healthy, c.myAddress) {
		healthy = append(healthy, c.myAddress)
	}
	return healthy
}

// IsLeader 判断本机是否为 leader。
// 规则：所有存活节点按地址字典序排序，最小的为 leader。
func (c *ClusterState) IsLeader() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	healthy := c.getSortedHealthyNodes()
	if len(healthy) == 0 {
		return true
	}
	return healthy[0] == c.myAddress
}

func (c *ClusterState) getSortedHealthyNodes() []string {
	healthy := c.getHealthyNodes()
	sort.Strings(healthy)
	return healthy
}

// LeaderAddress 返回当前 leader 的地址。
func (c *ClusterState) LeaderAddress() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	healthy := c.getSortedHealthyNodes()
	if len(healthy) > 0 {
		return healthy[0]
	}
	return c.myAddress
}

// Mode 返回当前集群模式（standalone 或 cluster）。
func (c *ClusterState) Mode() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.modeLocked()
}

func (c *ClusterState) modeLocked() string {
	if len(c.knownNodes) > 1 {
		return "cluster"
	}
	return "standalone"
}

// PublishInfo 写入集群状态到 HTTP 响应。
func (c *ClusterState) PublishInfo(w http.ResponseWriter) {
	c.mu.RLock()

	nodeList := make([]map[string]interface{}, 0, len(c.nodes)+1)
	for addr, node := range c.nodes {
		nodeList = append(nodeList, map[string]interface{}{
			"address":   addr,
			"node_id":   node.NodeID,
			"alive":     node.Alive,
			"last_ping": node.LastPingAt.Format(time.RFC3339),
		})
	}
	// 确保本机在列表中
	found := false
	for _, n := range nodeList {
		if n["address"] == c.myAddress {
			found = true
			break
		}
	}
	if !found {
		nodeList = append(nodeList, map[string]interface{}{
			"address":   c.myAddress,
			"node_id":   c.myNodeID,
			"alive":     true,
			"last_ping": time.Now().Format(time.RFC3339),
		})
	}

	healthy := c.getSortedHealthyNodes()
	resp := map[string]interface{}{
		"mode":    c.modeLocked(),
		"node_id": c.myNodeID,
		"address": c.myAddress,
		"leader":  healthy[0],
		"nodes":   nodeList,
	}
	c.mu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// PublishLeader 仅返回 leader 地址。
func (c *ClusterState) PublishLeader(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"leader": c.LeaderAddress()})
}

// StartHeartbeatLoop 在 follower 节点上启动，定期向其他节点发送心跳。
func (c *ClusterState) StartHeartbeatLoop() {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for range ticker.C {
		c.sendHeartbeats()
		c.DeregisterDeadNodes()
	}
}

func (c *ClusterState) sendHeartbeats() {
	c.mu.RLock()
	targets := make([]string, 0, len(c.knownNodes))
	for _, n := range c.knownNodes {
		if trimSlash(n) == trimSlash(c.myAddress) {
			continue
		}
		targets = append(targets, n)
	}
	c.mu.RUnlock()
	for _, t := range targets {
		go c.pingNode(t)
	}
}

func (c *ClusterState) pingNode(target string) {
	url := trimSlash(target) + "/api/cluster/ping"
	payload, _ := json.Marshal(map[string]string{
		"node_id": c.myNodeID,
		"address": c.myAddress,
	})
	req, err := http.NewRequest("POST", url, bytes.NewReader(payload))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("[cluster] heartbeat to %s failed: %v", target, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Printf("[cluster] heartbeat to %s returned %d", target, resp.StatusCode)
		return
	}
	var reply struct {
		ProbeCatalogDigest string `json:"probe_catalog_digest"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&reply) == nil {
		c.rememberCatalog(target, reply.ProbeCatalogDigest, time.Now())
	}
}

func (c *ClusterState) SetProbeCatalogDigest(digest string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.catalogDigest = digest
}

func (c *ClusterState) ProbeCatalogDigest() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.catalogDigest
}

func (c *ClusterState) rememberCatalog(address, digest string, now time.Time) {
	decoded, err := hex.DecodeString(digest)
	if err != nil || len(decoded) != 32 {
		digest = ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if contains(c.knownNodes, address) {
		c.peerCatalogs[address] = catalogObservation{Digest: strings.ToLower(digest), SeenAt: now}
	}
}

func (c *ClusterState) ProbeCatalogNodes(now time.Time) []ProbeCatalogNode {
	c.mu.RLock()
	defer c.mu.RUnlock()
	nodes := []ProbeCatalogNode{{Address: c.myAddress, Digest: c.catalogDigest, Local: true}}
	peers := append([]string(nil), c.knownNodes...)
	sort.Strings(peers)
	for _, address := range peers {
		if address == c.myAddress {
			continue
		}
		node := ProbeCatalogNode{Address: address}
		if seen := c.peerCatalogs[address]; now.Sub(seen.SeenAt) < deadThreshold {
			node.Digest = seen.Digest
		}
		nodes = append(nodes, node)
	}
	return nodes
}
