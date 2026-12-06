# Changelog

本项目所有重要变更均记录于此。

格式基于 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [Unreleased]

### 多主机值班运维

- 值班总览和备份策略页分别显示备份证据和定时计划状态，可从异常状态跳到对应任务历史。
- 管理员可创建、编辑和删除主机分组，并批量移动主机。首页、主机列表和告警使用同一分组筛选。
- 插件中心新增探测诊断，可查看清单加载结果和节点目录版本，新增可设置提前天数的证书到期预警模板。
- 备份策略支持登记恢复演练时间、结果和证据。演练结果与备份时效独立显示。

### 定时备份检查与值班总览

- 新增备份策略、定时检查、检查历史与健康概览。
- 告警页可认领备份异常、查看证据和通知投递结果。定时检查确认所有异常对象恢复后发送恢复通知。
- 首页优先展示待确认告警和备份健康，支持跳转到策略和告警详情。

### 插件与备份探测

- 插件中心支持搜索、分类和从目录创建实例。探测插件支持 Blackbox 远端模块和 Prometheus Exporter 指标，部署者可通过 JSON 清单增加目录项。
- 新增 Proxmox VE 归档和 ESXi / vCenter 备份成功标记的只读探测，可按主机、备份时限和状态检查虚拟机或容器。
- 定时探测支持连续失败与恢复通知。修复通知机器人回执判断、签名和新建停用渠道的状态保存。

### 定时探测
- 定时任务可绑定可用性探测，支持编辑、暂停、立即运行和查看最近 30 次执行结果
- 集群通过数据库领取到期任务，同一任务执行时避免重复运行，重启后继续按计划运行
- 探测页面支持更新配置、启停及查看最近运行时间、延迟和失败原因

### 使用体验与稳定性
- 修复路由懒加载导致页面无法渲染，统一菜单与路由权限、详情页标题和导航高亮，改善侧栏滚动与移动端导航
- 登录失败展示具体原因，登录成功后返回原页面；修改自己的密码需验证旧密码，成功后退出登录
- 前端节点故障转移仅重试安全的读取请求，写请求不自动重发；保留后端错误信息，业务错误不触发节点熔断
- 限制用户管理权限，阻止成员创建管理员或修改、删除其他用户；修复刷新令牌接口的认证检查
- 无 Agent 采集器持续跟随 Leader，角色变化时取消在途采集；修复集群状态锁、节点地址规范化及删除、禁用节点后的成员刷新
- 请求统计中间件保留 WebSocket 升级与响应刷新能力，修复 WebSSH 连接失败；退出时等待 HTTP 请求收尾
- 补充前端节点路由、权限导航、后端用户权限、集群切换及 WebSocket 回归验证

### 生产就绪加固
- 中间件链：RecoveryMiddleware（panic 捕获返回 500，不崩溃）、SecurityHeadersMiddleware（X-Content-Type-Options / X-Frame-Options / HSTS / Referrer-Policy / Permissions-Policy）、RequestBodyLimitMiddleware（POST/PUT/PATCH 上限 10MB，可配）
- CORS 生产化：`allowed_origins` 白名单模式（`server.mode: release` 时启用），开发模式仍通配
- DB 连接池配置：`max_open_conns=25`、`max_idle_conns=10`、`conn_max_lifetime=900s`、`conn_max_idle_time=5min`，可通过 config.yaml 或 `MSMP_DB_*` 环境变量调整
- Readiness 探针：`GET /api/ready`（DB 可用返回 200，否则 503，适用于 K8s readinessProbe）
- 结构化日志：`server.mode: release` 时切换为 slog JSON Handler
- 后端 Dockerfile：多阶段构建（golang:1.26-alpine → alpine:3.20），含 HEALTHCHECK
- `.env.example`：完整生产环境变量模板（MSMP_ 前缀覆盖机制）
- 启动配置校验：release 模式拒绝已知默认 JWT secret 和数据库密码，强制用户覆盖
- 分页 page_size clamp：请求 >100 时返回 100 行（此前静默回退到 20）
- 前端401 拦截器：JWT 过期自动清除登录态并跳转登录页
- User 模型新增 `must_change_password` 字段，seed 工具设置首次登录强制改密
- DB 备份/恢复脚本：`scripts/backup-db.sh`（pg_dump + gzip + 过期清理）、`scripts/restore-db.sh`（交互确认 + 恢复）

## [v0.1.5] - 2026-09-15

### 网络安全管理模块
- 端口暴露风险审计：基于端口清单 + 公网 IP，内置 18 类高风险端口表（SSH/数据库/缓存/Docker API 等），生成风险等级与加固建议
- 安全基线检查：通过 SSH 渠道执行（SSH root/密码登录、防火墙状态、SELinux、空密码账户），返回评分与加固建议
- 防火墙管理：通过 SSH 识别 firewalld/ufw，查看规则、放行/封禁端口
- 前端「网络安全」页面（端口风险 / 基线检查 / 防火墙管理三 Tab）
- 修复 PG 迁移遗留的主键 sequence 不同步问题

### 集群节点管理（前端）
- 新增前端「集群节点」页面：查看节点列表与在线状态、添加/编辑/删除/启停节点
- 节点持久化到数据库（`cluster_nodes` 表），前端操作后所有节点自动感知（30 秒周期刷新）
- 修复节点互发现：心跳基于已知节点列表发起（此前仅依赖运行时节点，节点无法互相发现）
- 新增集群节点 API：`GET/POST /api/cluster/nodes`、`PUT/DELETE /api/cluster/nodes/{id}`

### Release 产物扩展
- Agent 新增 macOS 产物：darwin amd64（Intel）/ arm64（Apple Silicon）
- Agent 新增 ESXi 产物（x86_64 静态二进制，复用 linux-amd64）+ 安装说明
- Agent 新增 Proxmox VE 产物（Debian，复用 linux-amd64）+ systemd 安装说明

### 插件框架
- 通用插件框架：统一 PluginMeta / 分类型接口 / 注册中心，采集（9 种）、探测（3 种）纳管为插件元数据
- 通知渠道插件：Webhook / 钉钉 / 飞书 / 企业微信 / 邮件 SMTP / Slack，可配置启用与测试
- 插件实例配置与启停（租户隔离），敏感字段（密钥/令牌）加密落库、响应掩码返回
- 告警分发升级：事件分发到全部启用通知实例，单渠道失败不阻断，无实例时回退既有 Webhook
- 插件管理页 + 动态配置表单（基于插件元数据渲染）
- 新增 1Panel 采集渠道（API Key HMAC-SHA256 认证）

### 多节点管道修复
- Agent 上报补发 Authorization 头（修复 v0.1.4 认证收紧后主机心跳 401 静默失败、全主机离线）
- Agent 熔断逻辑修复（连续 3 次失败熔断 60s，此前判断条件恒真未生效）
- 集群心跳修复（发送 node_id/address，地址解析改用 net.SplitHostPort）

### 发布产物重构
- Release 资产拆分为独立的 server 包与 agent 包（此前为混合全家桶，agent 无法单独分发）
- Server 包：linux amd64/arm64 为 tar.gz（含 install.sh systemd 安装脚本、frontend-dist、config.yaml、docker-compose.yml）；windows amd64 改为 zip
- Agent 包：linux amd64/arm64 为 tar.gz（含 agent-install.sh，自动生成 /etc/msmp-agent.env + systemd 服务）；windows amd64 为 zip（含 INSTALL.md 服务注册指南）
- Agent 独立包体积约 5.4MB（此前需下载约 20MB 的混合包）
- Release 构建注入版本号（Version/BuildTime/Commit，此前发布二进制版本显示为 dev）
- 新增 scripts/install.sh、scripts/agent-install.sh、scripts/WINDOWS-AGENT.md

## [v0.1.4] - 2026-09-10

### 虚拟化深度管理
- PVE + ESXi 快照管理（创建 / 恢复 / 删除，含审计）
- PVE 备份（vzdump 任务状态 + 备份文件列表）
- 虚拟机 / LXC 容器详情（配置 + 实时资源：CPU/内存/磁盘/网络/运行时长）
- 网络视图（PVE 网桥/bond/vlan + ESXi 端口组/分布式端口组）
- PVE 集群聚合视图（/cluster/resources：集群汇总 + 节点资源表）

### 平台加固
- SFTP 路径穿越修复（upload/download/mkdir/rename/delete 全路径校验）
- WebSSH Origin 白名单 + admin 角色强制 + 并发写锁
- Agent 端点认证收紧（heartbeat/assets/metrics 需 AgentToken）
- 登录失败锁定 + 速率限制 + IP 白名单（CIDR 支持）
- JWT claims 类型安全断言
- 告警抑制防自锁（type=alert_suppressed）+ 升级精确 ID 匹配
- PVE LoadAvg []string 类型修复 + ctx 传递 + TLS 校验可配置

### 平台能力
- Prometheus 格式 `/metrics` 自监控端点
- 时序数据降采样与保留策略（7 天降采样至 5 分钟，90 天清理）
- 可用性探测（HTTP/TCP/SSL）+ Cron 定时任务调度器
- WebSSH 会话录制与回放
- 进程/端口/软件包资产清单
- Agent 自动升级（版本上报 + 服务端下发 + 自更新）

### 工程化
- 零停机更新工具（systemd unit + watchdog + update.sh + PM2 配置）
- 优雅退出（Shutdown 超时 + Server 超时配置）
- 构建版本注入（ldflags Version/BuildTime/Commit）
- Metrics 空窗口回退（离线主机仍显示最后指标曲线）

## [v0.1.0] - 2026-09-06

### 新增
- 主机监控（Agent + 无 Agent 多渠道：SSH / Windows Admin Center / 宝塔面板 / Prometheus / SNMP / WinRM / vSphere）
- 阈值告警规则 + 告警工程化（抑制 / 静默 / 升级）
- 浏览器内 WebSSH 远程终端
- SFTP 远程文件管理
- ESXi/vCenter vSphere API 采集（虚拟机列表、电源操作、数据存储）
- Proxmox VE 支持（QEMU 虚拟机 + LXC 容器列表、电源操作、节点指标聚合、数据存储）
- MCP AI 工具体系（危险操作人工审批）
- 多租户隔离、角色权限、AES-256-GCM 凭据加密、审计日志

### 安全加固
- SFTP 路径穿越修复（upload/download/mkdir/rename/delete 全路径校验）
- WebSSH Origin 校验 + admin 角色强制检查 + 并发写锁
- Agent 端点认证收紧（heartbeat/assets/metrics 需 AgentToken）
- 登录失败锁定（可配置次数/时长）+ 速率限制
- IP 白名单支持 CIDR 写法
- JWT claims 类型安全检查
- 告警抑制记录独立 type（alert_suppressed），防止自锁续期
- 告警升级精确 ID 匹配 + 升级通知 webhook
- PVE LoadAvg 类型修复（string→float64 解析）+ 空数组防护
- PVE ctx 传递修复 + InsecureSkipVerify 可配置
- PVE Storage Node JSON tag 修正
- 完整 README、MIT License
- 单元测试（危险命令检测、凭据加解密、告警引擎）
- GitHub Actions CI（构建 + 测试 + 静态检查）
- GitHub Releases（tag push 自动打包多平台二进制）
- Dockerfile + docker-compose 容器化部署
- Makefile 统一构建命令
- Prometheus 格式 `/metrics` 自监控端点（请求数/错误数/GC/主机/Agent 计数）
- 时序数据降采样与保留策略（默认 7 天降采样至 5 分钟粒度，90 天自动清理）
- 登录失败锁定（5 次失败锁定 10 分钟）+ IP 白名单（config.yaml 配置）

[v0.1.4]: https://github.com/steven42121/MSMP/releases/tag/v0.1.4
[v0.1.0]: https://github.com/steven42121/MSMP/releases/tag/v0.1.0
