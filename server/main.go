package main

import (
	"bufio"
	"context"
	"errors"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"MSMP/server/clustering"
	"MSMP/server/config"
	"MSMP/server/controllers"
	"MSMP/server/db"
	"MSMP/server/metrics"
	"MSMP/server/models"
	"MSMP/server/services"
)

// 编译时通过 -ldflags "-X main.Version=x.y.z" 注入，未注入时默认为 dev。
var (
	Version   = "dev"
	BuildTime = ""
	Commit    = ""
)

func main() {
	log.Println("MSMP Server Starting...")
	runtimeCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// 加载配置
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// 配置结构化日志
	if cfg.Server.Mode == "release" {
		slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	}
	log.Printf("Config loaded: server=%s, db_driver=%s", cfg.Server.Addr, cfg.DB.Driver)
	controllers.SetBuildVersion(Version)
	log.Printf("Build: version=%s build_time=%s commit=%s", Version, BuildTime, Commit)
	controllers.InitAllowedOrigins()

	// 初始化数据库
	if err := db.Init(cfg); err != nil {
		log.Fatalf("Failed to init database: %v", err)
	}
	log.Println("Database initialized successfully")

	// 初始化凭证服务（WebSSH 等场景使用）
	if credSvc, err := services.NewCredentialService(cfg); err != nil {
		log.Printf("Warning: credential service init failed: %v (SSH features disabled)", err)
	} else {
		services.GlobalCredSvc = credSvc
		log.Println("Credential service initialized")
	}

	// 初始化集群状态
	clusterState := clustering.NewClusterState(cfg)
	clusterState.SetProbeCatalogDigest(controllers.ProbeCatalogDigest())
	// 从数据库加载集群节点（优先于静态配置 server.nodes）
	controllers.LoadClusterNodes(clusterState)
	// 定期刷新节点列表（前端增删节点后各节点自动感知）
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			controllers.LoadClusterNodes(clusterState)
		}
	}()

	// 初始化会话录制器
	sessionsDir := filepath.Join("data", "sessions")
	os.MkdirAll(sessionsDir, 0755)
	controllers.InitSessionRecorder("data")
	log.Println("Session recorder initialized")

	// 启动离线检测
	go controllers.StartOfflineChecker(cfg.Agent.OfflineAfterSec)

	// 启动告警升级检查器
	go controllers.StartEscalationChecker()

	// 启动时序数据降采样与保留策略清理
	controllers.StartDownsampleCleanup()

	// 各节点从共享数据库领取到期任务。退出时等待执行结果落库。
	cronDone := make(chan struct{})
	go controllers.RunProbeNotificationSender(runtimeCtx, db.DB)
	go func() {
		defer close(cronDone)
		services.RunCronScheduler(runtimeCtx, db.DB, controllers.ExecuteCronJob)
	}()

	// 每个节点持续观察角色变化，在当前 leader 上执行无 Agent 采集。
	controllers.StartCollectorScheduler(runtimeCtx, clusterState.IsLeader)

	// 启动心跳循环（所有节点互发心跳，用于节点发现与存活状态维护）
	go clusterState.StartHeartbeatLoop()

	// 注册路由
	mux := http.NewServeMux()

	// Agent 相关接口
	mux.HandleFunc("/api/agents/register", controllers.AgentRegisterHandler)
	mux.HandleFunc("/api/agents/heartbeat", controllers.AgentHeartbeatHandler)
	mux.HandleFunc("/api/agents/assets", controllers.AgentAssetReportHandler)
	mux.HandleFunc("/api/agents/metrics", controllers.AgentMetricReportHandler)
	mux.HandleFunc("/api/agents/tasks/", controllers.AgentTaskHandler)
	mux.HandleFunc("/api/agents/upgrade/", controllers.AgentUpgradeHandler)

	// 认证接口
	mux.HandleFunc("/api/auth/login", controllers.LoginHandler)
	mux.HandleFunc("/api/auth/refresh", controllers.RefreshTokenHandler)

	// 主机管理接口
	mux.HandleFunc("/api/hosts", controllers.Audit("manage", "host", controllers.HostsHandler))
	mux.HandleFunc("/api/hosts/", controllers.HostDetailHandler)
	mux.HandleFunc("/api/host-groups", controllers.RequireRole([]string{"admin", "member"}, controllers.HostGroupsHandler))
	mux.HandleFunc("/api/host-groups/", controllers.RequireRole([]string{"admin", "member"}, controllers.HostGroupHandler))
	mux.HandleFunc("/api/backup-targets", controllers.RequireRole([]string{"admin"}, controllers.BackupTargetsHandler))
	mux.HandleFunc("/api/backup-policies", controllers.RequireRole([]string{"admin"}, controllers.BackupPoliciesHandler))
	mux.HandleFunc("/api/backup-policies/", controllers.RequireRole([]string{"admin"}, controllers.BackupPolicyHandler))

	// 采集渠道管理接口（无 Agent 采集）
	mux.HandleFunc("/api/channels/ssh-keypair", controllers.RequireRole([]string{"admin"}, controllers.SSHKeypairHandler))
	mux.HandleFunc("/api/channels/", controllers.RequireRole([]string{"admin"}, controllers.ChannelDetailHandler))

	// 监控数据接口
	mux.HandleFunc("/api/metrics", controllers.MetricsHandler)

	// 任务管理接口
	mux.HandleFunc("/api/tasks", controllers.Audit("manage", "task", controllers.TasksHandler))
	mux.HandleFunc("/api/tasks/", controllers.TaskDetailHandler)

	// 事件/告警接口
	mux.HandleFunc("/api/alerts", controllers.AlertsHandler)
	mux.HandleFunc("/api/alerts/", controllers.AlertDetailHandler)
	mux.HandleFunc("/api/alert-rules", controllers.Audit("manage", "alert_rule", controllers.RequireRole([]string{"admin"}, controllers.AlertRulesHandler)))
	mux.HandleFunc("/api/alert-rules/", controllers.RequireRole([]string{"admin"}, controllers.AlertRuleDetailHandler))
	mux.HandleFunc("/api/alert-suppressions", controllers.Audit("manage", "alert_suppression", controllers.RequireRole([]string{"admin"}, controllers.AlertSuppressionsHandler)))
	mux.HandleFunc("/api/alert-suppressions/", controllers.RequireRole([]string{"admin"}, controllers.AlertSuppressionDetailHandler))
	mux.HandleFunc("/api/alert-silences", controllers.Audit("manage", "alert_silence", controllers.RequireRole([]string{"admin"}, controllers.AlertSilencesHandler)))
	mux.HandleFunc("/api/alert-silences/", controllers.RequireRole([]string{"admin"}, controllers.AlertSilenceDetailHandler))
	mux.HandleFunc("/api/alert-escalations", controllers.Audit("manage", "alert_escalation", controllers.RequireRole([]string{"admin"}, controllers.AlertEscalationsHandler)))
	mux.HandleFunc("/api/alert-escalations/", controllers.RequireRole([]string{"admin"}, controllers.AlertEscalationDetailHandler))
	mux.HandleFunc("/api/alert-stats", controllers.RequireRole([]string{"admin", "member"}, controllers.AlertStatsHandler))
	mux.HandleFunc("/api/maintenance/flush-caches", controllers.RequireRole([]string{"admin"}, controllers.FlushCachesHandler))

	// 插件管理
	mux.HandleFunc("/api/plugins", controllers.RequireRole([]string{"admin"}, controllers.PluginsHandler))
	mux.HandleFunc("/api/plugins/probe-diagnostics", controllers.RequireRole([]string{"admin"}, func(w http.ResponseWriter, r *http.Request) {
		controllers.ProbeCatalogDiagnosticsHandler(w, r, clusterState)
	}))
	mux.HandleFunc("/api/plugins/instances", controllers.RequireRole([]string{"admin"}, controllers.PluginInstancesHandler))
	mux.HandleFunc("/api/plugins/instances/", controllers.RequireRole([]string{"admin"}, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/test") {
			controllers.PluginInstanceTestHandler(w, r)
			return
		}
		controllers.PluginInstanceDetailHandler(w, r)
	}))

	// 网络安全管理
	mux.HandleFunc("/api/security/risks", controllers.RequireRole([]string{"admin"}, controllers.SecurityRisksHandler))
	mux.HandleFunc("/api/security/baseline/", controllers.RequireRole([]string{"admin"}, controllers.SecurityBaselineHandler))
	mux.HandleFunc("/api/security/firewall/", controllers.RequireRole([]string{"admin"}, controllers.SecurityFirewallHandler))

	// 租户和用户管理
	mux.HandleFunc("/api/tenants", controllers.Audit("manage", "tenant", controllers.RequireRole([]string{"admin"}, controllers.TenantsHandler)))
	mux.HandleFunc("/api/users", controllers.Audit("manage", "user", controllers.RequireRole([]string{"admin"}, controllers.UsersHandler)))
	mux.HandleFunc("/api/users/", controllers.Audit("manage", "user", controllers.UserDetailHandler))

	// 系统维护
	mux.HandleFunc("/api/maintenance/downsample", controllers.RequireRole([]string{"admin"}, controllers.DownsampleHandler))

	// 会话录制（仅管理员）
	mux.HandleFunc("/api/sessions", controllers.RequireRole([]string{"admin"}, controllers.SessionRecordingsHandler))
	mux.HandleFunc("/api/sessions/", controllers.RequireRole([]string{"admin"}, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/audit") {
			controllers.SessionAuditHandler(w, r)
			return
		}
		controllers.SessionDownloadHandler(w, r)
	}))

	// 可用性探测
	mux.HandleFunc("/api/probes/types", controllers.RequireRole([]string{"admin", "member"}, controllers.ProbeTypesHandler))
	mux.HandleFunc("/api/probes", controllers.RequireRole([]string{"admin", "member"}, controllers.ProbesHandler))
	mux.HandleFunc("/api/probes/", controllers.RequireRole([]string{"admin", "member"}, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/probes/run" || r.URL.Path == "/api/probes/" {
			// /api/probes/run 不匹配具体 ID，交给下面处理
			http.NotFound(w, r)
			return
		}
		// /api/probes/{id}/run
		if strings.HasSuffix(r.URL.Path, "/run") {
			controllers.ProbeRunHandler(w, r)
			return
		}
		controllers.ProbeDetailHandler(w, r)
	}))

	// Cron 定时任务
	mux.HandleFunc("/api/cron-jobs", controllers.RequireRole([]string{"admin"}, controllers.CronJobsHandler))
	mux.HandleFunc("/api/cron-jobs/", controllers.RequireRole([]string{"admin"}, func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, "/run"):
			controllers.CronJobRunHandler(w, r)
		case strings.HasSuffix(path, "/logs"):
			controllers.CronJobLogsHandler(w, r)
		default:
			controllers.CronJobDetailHandler(w, r)
		}
	}))

	// Agent Token 管理
	mux.HandleFunc("/api/agent-tokens", controllers.Audit("manage", "agent_token", controllers.RequireRole([]string{"admin"}, controllers.AgentTokensHandler)))
	mux.HandleFunc("/api/agent-tokens/", controllers.RequireRole([]string{"admin"}, controllers.AgentTokenDetailHandler))

	// 审计日志
	mux.HandleFunc("/api/audit-logs", controllers.RequireRole([]string{"admin"}, controllers.AuditLogsHandler))

	// 系统设置
	mux.HandleFunc("/api/settings", controllers.Audit("manage", "setting", controllers.RequireRole([]string{"admin"}, controllers.SettingsHandler)))

	// 健康检查与就绪探针
	mux.HandleFunc("/api/health", controllers.HealthHandler)
	mux.HandleFunc("/api/ready", controllers.ReadinessHandler)

	// AI 能力接口
	mux.HandleFunc("/api/llm/settings", controllers.RequireRole([]string{"admin"}, controllers.LLMSettingsHandler))
	mux.HandleFunc("/api/ai/chat", controllers.AIChatHandler)
	mux.HandleFunc("/api/ai/analyze-alert/", controllers.AIAnalyzeHandler)
	mux.HandleFunc("/api/ai/generate-report", controllers.AIGenerateReportHandler)

	// MCP 工具接口
	mux.HandleFunc("/api/mcp/tools", controllers.RequireRole([]string{"admin"}, controllers.MCPToolsHandler))
	mux.HandleFunc("/api/mcp/propose", controllers.MCPProposeHandler)
	mux.HandleFunc("/api/mcp/approvals", controllers.MCPApprovalsHandler)
	mux.HandleFunc("/api/mcp/approvals/", controllers.MCPApprovalActionHandler)

	// 集群管理接口
	mux.HandleFunc("/api/cluster/info", func(w http.ResponseWriter, r *http.Request) {
		controllers.ClusterInfoHandler(w, r, clusterState)
	})
	mux.HandleFunc("/api/cluster/ping", func(w http.ResponseWriter, r *http.Request) {
		controllers.ClusterPingHandler(w, r, clusterState)
	})
	mux.HandleFunc("/api/cluster/leader", func(w http.ResponseWriter, r *http.Request) {
		controllers.ClusterLeaderHandler(w, r, clusterState)
	})
	mux.HandleFunc("/api/cluster/nodes", controllers.RequireRole([]string{"admin"}, func(w http.ResponseWriter, r *http.Request) {
		controllers.ClusterNodesHandler(w, r, clusterState)
	}))
	mux.HandleFunc("/api/cluster/nodes/", controllers.RequireRole([]string{"admin"}, func(w http.ResponseWriter, r *http.Request) {
		controllers.ClusterNodeDetailHandler(w, r, clusterState)
	}))

	// /metrics 端点：Prometheus 抓取服务器自监控指标（无需认证）
	mux.Handle("/metrics", http.HandlerFunc(metrics.Handler))

	// 应用中间件链：CORS → Panic Recovery → 请求计数 → 安全头 → Body 限制 → JWT 认证
	handler := controllers.CORSMiddleware(
		controllers.RecoveryMiddleware(
			requestCounterMiddleware(
				controllers.SecurityHeadersMiddleware(
					controllers.RequestBodyLimitMiddleware(
						controllers.AuthMiddleware(mux))))))

	// 定期清理过期的登录失败记录（每 5 分钟）
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			controllers.CleanExpiredAttempts(600)
		}
	}()

	// 定期刷新资源计数（每 30 秒）
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			var hostCount, agentOnline, metricCount int64
			db.DB.Model(&models.Host{}).Count(&hostCount)
			db.DB.Model(&models.Host{}).Where("status = ?", "online").Count(&agentOnline)
			db.DB.Model(&models.MetricSample{}).Count(&metricCount)
			metrics.Global.HostCount.Store(hostCount)
			metrics.Global.AgentCount.Store(agentOnline)
			metrics.Global.MetricCount.Store(metricCount)
		}
	}()

	srv := &http.Server{
		Addr:              cfg.Server.Addr,
		Handler:           handler,
		ReadTimeout:       30 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	// 先创建 server 再监听退出信号，并等待 Shutdown 完成再退出主协程。
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-runtimeCtx.Done()
		log.Println("Shutting down server (graceful) ...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("Graceful shutdown timeout, forcing close: %v", err)
			_ = srv.Close()
		}
		select {
		case <-cronDone:
		case <-shutdownCtx.Done():
			log.Println("Timed out waiting for cron runs to stop")
		}
		log.Println("Server stopped")
	}()

	log.Printf("MSMP Server listening on %s", cfg.Server.Addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("Server failed: %v", err)
	}
	<-shutdownDone
}

// requestCounterMiddleware 包装内层 handler，统计请求数与错误数。
func requestCounterMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		metrics.Global.ObserveRequest(rec.status >= 400)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.wroteHeader {
		return
	}
	// Informational responses do not commit the final response status.
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		r.ResponseWriter.WriteHeader(code)
		return
	}
	r.wroteHeader = true
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(p)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *statusRecorder) Flush() {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(r.ResponseWriter).Flush()
}

// gorilla/websocket requires Hijacker on the outermost response writer.
func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("response writer does not support hijacking")
	}
	conn, rw, err := h.Hijack()
	if err == nil {
		r.status = http.StatusSwitchingProtocols
		r.wroteHeader = true
	}
	return conn, rw, err
}
