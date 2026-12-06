# MSMP — Mix System Manage Platform

跨平台服务器运维管理平台，统一管理 Windows、Windows Server、Linux、macOS、ESXi、Proxmox VE 等主机。

<p align="center">
  <b>监控可视化</b> · <b>智能告警</b> · <b>远程终端</b> · <b>文件管理</b> · <b>虚拟化采集</b> · <b>插件体系</b> · <b>AI 运维</b> · <b>网络安全管理</b> · <b>多节点集群</b>
</p>

## 功能特性

| 能力 | 说明 |
|------|------|
| **主机监控** | Agent 采集 + 9 种无 Agent 渠道（SSH / Windows Admin Center / 宝塔面板 / 1Panel / Prometheus / SNMP / WinRM / vSphere / Proxmox VE），CPU、内存、磁盘、网络、进程、负载、GPU 等指标 |
| **智能告警** | 阈值规则 + 抑制（防风暴）+ 静默（维护窗口）+ 升级（未处理自动升级）；通知分发到多渠道（Webhook / 钉钉 / 飞书 / 企业微信 / 邮件 SMTP / Slack） |
| **远程终端** | 浏览器内 WebSSH + 会话录制回放；SFTP 文件浏览、上传、下载、重命名 |
| **虚拟化管理** | ESXi vSphere + Proxmox VE：虚拟机/容器电源操作、快照管理、备份、guest 详情、数据存储、网络、集群聚合视图 |
| **插件体系** | 可搜索的插件库，通知渠道实例管理，内置探测与基于 JSON 清单的 Exporter 扩展 |
| **AI 运维** | AI 助手对话、告警根因分析、报告生成，可配置大模型（LLM）；MCP 工具体系（危险操作人工审批） |
| **网络安全管理** | 端口暴露风险审计（18 类高风险端口）、安全基线检查、防火墙管理（firewalld/ufw） |
| **多节点集群** | 统一 PostgreSQL 共享库，节点自动选举 leader，前端节点管理，nginx 负载均衡，一键多节点部署 |
| **可用性探测** | HTTP、TCP、SSL、Blackbox 模块和 Exporter 指标探测，支持 Cron 调度、故障与恢复通知 |
| **备份探测** | 定时检查 Proxmox VE 归档和 ESXi / vCenter 作业标记，在首页查看结果、异常和恢复 |
| **可观测性** | Prometheus 格式 `/metrics`、时序降采样与保留策略、进程/端口/软件包资产清单 |
| **Agent 运维** | 任务下发（远程命令执行）、自动升级（服务端下发）、多节点故障转移、优雅退出、零停机更新 |
| **安全** | 多租户隔离、角色权限（admin/member）、AES-256-GCM 凭据加密、审计日志、登录锁定、IP 白名单 |

## 使用与扩展探测插件

在「插件中心」中搜索 Redis、PostgreSQL、MySQL、证书到期预警或 Blackbox，新建探测并填写目标。指标插件读取已有 Exporter 的完整 `/metrics` 地址。证书到期预警默认在有效期少于 30 天时判定异常。Blackbox 插件使用已部署 Exporter 中的 HTTP、TCP、DNS、ICMP 等模块。保存后可手动验证，再到「定时任务」选择探测和 Cron 表达式。

在「插件中心 → 探测诊断」查看当前节点加载的清单、失败原因和各节点的目录指纹。节点暂未返回指纹时显示「暂无数据」。

勾选「故障与恢复通知」后，连续两次定时探测确认目标不可用会触发一次故障消息，随后首次恢复会发送恢复消息及持续时间。接收方是本租户已启用的通知渠道。手动验证、Exporter 认证失败或缺少指标不计入故障次数。

### 加入自定义插件

将下列内容保存为 UTF-8 文件 `app-ready.json`，放入服务端环境变量 `MSMP_PROBE_CATALOG_DIR` 指定的目录，然后重启服务。Docker 部署须将该目录挂载到容器，多节点部署须在每个节点使用相同的清单和版本。插件启动时注册，可在插件目录、探测表单和定时任务中使用。

```json
{
  "version": 1,
  "id": "app-ready",
  "name": "应用就绪状态",
  "description": "读取应用 Exporter 的 /metrics，检查 app_ready 是否为 1。",
  "driver": "prometheus_metric",
  "metric": "app_ready",
  "equals": 1
}
```

- `prometheus_metric` 支持 Prometheus 文本格式中的单个无标签样本，指标必须等于 `equals`。指标缺失、重复或响应无法读取时显示执行错误。
- `blackbox` 使用 `module` 代替 `metric` 和 `equals`，值为现有 Blackbox Exporter 中的模块名，例如 `tcp_connect`。用户在页面填写目标和 Exporter 地址。
- `id` 使用小写字母开头，最多 16 个小写字母、数字或短横线。应保留已有插件的 ID，已保存的探测通过它查找插件。清单有误或 ID 冲突时，服务记录启动诊断并继续加载其他清单。每个 JSON 文件对应一个插件。[内置清单示例](server/probecatalog/builtin)

### 虚拟化备份探测

管理员在「备份探测」中选择已启用 PVE 或 vSphere 采集渠道的主机，设置允许的最大备份年龄，再运行检查。默认窗口为 24 小时。

在「备份探测」创建策略后，点击「立即检查」即可按保存的备份时限运行并查看结果。每项策略保留最近 30 次检查记录，并标记手动或定时来源。需要持续检查时，可为策略添加定时任务。策略可以选择一个已启用的通知渠道，也可以发往租户的所有启用渠道。

值班总览和策略页同时显示备份证据与计划状态。计划到期两分钟仍未被领取时显示逾期，已领取的任务租约到期且未完成时显示中断。点计划状态可查看对应定时任务的历史。完成恢复演练后，打开策略的「历史」并记录演练时间、结果和证据。

定时检查发现超时或缺少备份时，按策略建立一条告警。管理员可在「告警」认领并查看通知投递记录。此前异常的对象全部取得时限内的证据后，告警自动恢复。平台读取失败和证据无法确认会在检查结果中显示，已有告警继续保留。

- **Proxmox VE** 按当前 VMID 查找可见备份存储中的归档，列出最新归档标识和时间。存储离线、权限不足或证据不完整时，页面会提示覆盖范围。
- **VMware ESXi / vCenter** 读取备份工具在成功完成作业后写入虚拟机高级设置的 `guestinfo.msmp.lastSuccessfulBackup`，值为带时区的 RFC3339 时间，例如 `2026-12-04T10:00:00Z`。缺失或无效的标记显示为「无法确认」。虚拟机快照不会被计入备份。
- 报告用于检查备份证据的新鲜度。实际可恢复性需通过恢复演练验证。

### 主机分组

管理员可在「主机管理 → 管理分组」创建业务或环境分组，勾选主机后批量移动。首页、主机列表和告警均支持按分组筛选，首页跳转保留筛选条件。分组属于当前租户，每台主机可属于一个分组，删除分组后成员主机显示为未分组。

## 技术栈

- **后端**：Go，标准库 `net/http` + GORM（PostgreSQL，SQLite 用于本地快速验证）
- **前端**：React 18 + Vite 5 + Ant Design 5 + Zustand + ECharts
- **Agent**：Go 静态编译的独立二进制（linux / darwin / windows / arm64），gopsutil 采集
- **远程协议**：SSH / SFTP / WinRM / SNMP / vSphere（govmomi）/ Proxmox VE / 1Panel（REST API）

## 架构

```
                    ┌──────────────────────────────┐
                    │         PostgreSQL（共享库）     │
                    └──────────────▲───────────────┘
                                   │
        ┌──────────────────────────┼──────────────────────────┐
        │                          │                          │
┌───────▼───────┐          ┌───────▼───────┐          ┌───────▼───────┐
│  Server 节点 1 │◀──心跳──▶│  Server 节点 2 │◀──心跳──▶│  Server 节点 N │
│   (leader)    │          │   (follower)   │          │   (follower)   │
└───────▲───────┘          └───────▲───────┘          └───────▲───────┘
        │  REST/WebSocket          │                          │
        └────────────────┬─────────┴──────────────────────────┘
                         │ nginx 负载均衡
                  ┌──────▼───────┐
                  │   前端 React   │
                  └──────────────┘
                         ▲
                         │ 心跳 / 指标 / 资产上报
        ┌────────────────┼────────────────┐
        ▼                ▼                ▼
     Agent(Linux)    Agent(macOS)    无 Agent 远程采集
   (CPU/内存/进程...)  (darwin)     (SSH/WinRM/SNMP/vSphere/PVE/1Panel)
```

## 快速开始

### 前置要求

- Go 1.26+（自动下载工具链）
- Node.js 18+
- PostgreSQL（默认存储）或 SQLite（本地快速验证）

### 1. 启动数据库

默认使用 PostgreSQL，先准备数据库：

```bash
# 使用 Docker
docker run -d --name msmp-pg -e POSTGRES_USER=msmp -e POSTGRES_PASSWORD=msmp123 \
  -e POSTGRES_DB=msmp -p 5432:5432 postgres:16-alpine
```

也可以直接用 Docker Compose 一键部署（见下文），或改用 SQLite。

### 2. 启动后端

```bash
cd server
go run main.go
```

后端默认监听 `:8080`，配置见 `server/config.yaml`（默认 `db.driver=postgres`）。首次启动自动建表。

### 3. 启动前端

```bash
cd frontend
npm install
npm run dev
```

前端监听 `:5173`，`/api` 反向代理到后端 `:8080`。访问 http://localhost:5173。

### 4. 部署 Agent

```bash
cd agent
go build -o msmp-agent .
MSMP_SERVER_URLS=http://your-server:8080 AGENT_UUID=host-001 AGENT_TOKEN=xxx ./msmp-agent
```

Agent 环境变量：

| 变量 | 说明 |
|------|------|
| `MSMP_SERVER_URLS` | 服务端地址（逗号分隔多节点，自动故障转移） |
| `AGENT_UUID` | 主机标识，留空则用 hostname |
| `AGENT_TOKEN` | Agent 接入凭证 |

## Docker 部署

单机：

```bash
docker compose up -d
```

多节点集群（PostgreSQL + 3 个 server 节点 + 前端负载均衡 + Agent）：

```bash
docker compose -f docker-compose.cluster.yml up -d
```

详细说明见 `.monkeycode/docs/CLUSTER_DEPLOY.md`。

## 配置

核心配置项位于 `server/config.yaml`，全部支持 `MSMP_` 前缀环境变量覆盖：

| 配置 | 环境变量 | 说明 |
|------|---------|------|
| `server.addr` | `MSMP_SERVER_ADDR` | 后端监听地址，默认 `:8080` |
| `server.advertise_addr` | `MSMP_SERVER_ADVERTISE_ADDR` | 集群内通告地址（leader 选举用） |
| `server.nodes` | `MSMP_SERVER_NODES` | 集群节点列表（逗号分隔） |
| `server.node_id` | `MSMP_SERVER_NODE_ID` | 当前节点标识 |
| `db.driver` | `MSMP_DB_DRIVER` | `postgres`（默认）或 `sqlite` |
| `db.dsn` | `MSMP_DB_DSN` | PostgreSQL DSN |
| `jwt.secret` | `MSMP_JWT_SECRET` | JWT 签名密钥，**生产环境务必修改** |
| `security.credentialkey` | `MSMP_SECURITY_CREDENTIALKEY` | 32 字节 base64 密钥，加密采集渠道凭据（所有节点需一致） |

生成凭据密钥：

```bash
python3 -c "import os,base64;print(base64.b64encode(os.urandom(32)).decode())"
```

## 构建

从仓库根目录执行。后端需要 Go 1.26.1 或更高版本，默认产物为 `dist/msmp-server`。

```bash
# 本机后端二进制
make server

# 后端交叉编译示例（Linux ARM64）
GOOS=linux GOARCH=arm64 make server SERVER_OUTPUT=dist/msmp-server-linux-arm64

# 构建 Compose 使用的后端镜像
docker compose build backend

# 前端（产物在 frontend/dist/）
make frontend

# Agent 全平台
make agent
```

可用 `make server VERSION=v0.1.5` 指定产物版本，或用 `GO=/path/to/go` 指定 Go 可执行文件。镜像也支持直接构建，例如 `docker build --build-arg VERSION=v0.1.5 -t msmp-backend:local server`。

Release 二进制包支持 Linux AMD64、Linux ARM64 和 Windows AMD64。需要使用 Compose 时，请在源码仓库执行上面的镜像构建命令。

## 项目文档

- 架构设计：当前工作区 内的 `.monkeycode/docs/ARCHITECTURE.md`
- 接口文档：当前工作区 内的 `.monkeycode/docs/INTERFACES.md`
- 多节点部署：当前工作区 内的 `.monkeycode/docs/CLUSTER_DEPLOY.md`
- 开发者指南：当前工作区 内的 `.monkeycode/docs/DEVELOPER_GUIDE.md`

## 验证

```bash
cd server && go test ./... && go vet ./...
cd ../agent && go test ./... && go vet ./...
cd ../frontend && npm test && npm run build
```

前端回归测试使用 Node.js 内置测试运行器，覆盖节点故障转移、写请求不重试及导航权限。
集群采集器持续检查当前 Leader，角色切换时取消原节点正在进行的采集；被删除或禁用的远端节点不再参与选举。
现有选举基于心跳与地址排序，不提供网络分区下的互斥保证。

## Roadmap

### 已完成
- [x] 多源主机监控（Agent + 9 种无 Agent 渠道）
- [x] 阈值告警 + 抑制/静默/升级 + 多渠道通知
- [x] WebSSH + 会话录制回放 + SFTP 文件管理
- [x] ESXi/vSphere + Proxmox VE 虚拟化管理（电源/快照/备份/详情/网络/集群）
- [x] 1Panel 采集渠道
- [x] 通用插件框架（通知/采集/探测）
- [x] 网络安全管理（端口风险 / 基线检查 / 防火墙管理）
- [x] 多节点集群 + PostgreSQL 共享库 + 一键部署
- [x] Prometheus /metrics + 时序降采样 + 保留策略
- [x] 可用性探测 + Cron 调度
- [x] Agent 自动升级 + 零停机更新
- [x] 多租户隔离、角色权限、AES-256-GCM 凭据加密
- [x] Docker 部署 + GitHub Release 多平台打包（linux/darwin/windows/arm64/esxi/pve）
- [x] 采集调度器随运行时 Leader 切换启停，取消降级节点的在途采集

### 计划中
- [ ] VM 创建/克隆/迁移（待真实 PVE/ESXi 环境验证）
- [ ] noVNC / WebMKS 虚拟控制台（待真实环境）
- [ ] 移动端只读查看器（PWA）
- [ ] 主机组维度细粒度权限

## License

[MIT](LICENSE)
