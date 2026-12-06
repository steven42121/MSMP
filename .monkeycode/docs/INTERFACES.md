# 接口文档

## 认证

所有需要认证的接口在请求头中携带：
```
Authorization: Bearer <jwt_token>
```

Token 通过 `/api/auth/login` 获取：
```json
POST /api/auth/login
{ "username": "admin", "password": "..." }

// 响应
{ "token": "eyJ...", "user": {...}, "expire_at": "2026-09-02T..." }
```

刷新 Token：
```
POST /api/auth/refresh（需有效 Authorization）
```

未认证请求返回 `401 {"error":"unauthorized"}`。

---

## Agent 接口

| Method | Path | 说明 |
|--------|------|------|
| POST | `/api/agents/register` | Agent 首次注册，返回 host UUID |
| POST | `/api/agents/heartbeat` | 心跳，携带 UUID |
| POST | `/api/agents/assets` | 资产全量上报（每 5 分钟） |
| POST | `/api/agents/metrics` | 指标上报（每 60 秒） |
| GET | `/api/agents/tasks/{token}` | 任务轮询 |

请求体示例（指标）：
```json
{
  "uuid": "xxx",
  "cpu_percent": 23.5,
  "mem_percent": 45.2,
  "mem_used": 7516192768,
  "mem_total": 16777216000,
  "disk_used": 53687091200,
  "disk_total": 214748364800,
  "net_rx_bps": 1234567890,
  "net_tx_bps": 987654321,
  "load1": 0.5,
  "load5": 0.3,
  "load15": 0.2,
  "uptime_sec": 86400
}
```

---

## 主机管理

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/hosts` | 列出当前租户所有主机 |
| POST | `/api/hosts` | 手动添加主机 |
| DELETE | `/api/hosts` | 批量删除（`{"ids":[...]}`） |
| GET | `/api/hosts/{uuid}` | 主机详情 |
| PUT | `/api/hosts/{uuid}` | 更新部分字段（hostname, os_version） |
| DELETE | `/api/hosts/{uuid}` | 删除主机 |

### 子资源

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/hosts/{uuid}/metrics?limit=N` | 监控样本（默认 60 条） |
| GET | `/api/hosts/{uuid}/events?limit=N` | 事件列表 |
| GET | `/api/hosts/{uuid}/assets?limit=N` | 资产快照 |
| GET | `/api/hosts/{uuid}/tags` | 标签列表 |
| POST | `/api/hosts/{uuid}/tags` | 添加标签 `{key, value}` |
| DELETE | `/api/hosts/{uuid}/tags/{id}` | 删除标签 |
| GET | `/api/hosts/{uuid}/channels` | 采集渠道列表（脱敏） |
| POST | `/api/hosts/{uuid}/channels` | 创建采集渠道（自动触发探测） |

---

## 采集渠道管理（无 Agent 采集）

**权限**: 全部需 `admin` 角色。

| Method | Path | 说明 |
|--------|------|------|
| POST | `/api/channels/ssh-keypair?host_uuid=xxx` | 生成 SSH 密钥对，返回公钥与一键安装命令 |
| GET | `/api/channels/{id}` | 渠道详情（脱敏） |
| PUT | `/api/channels/{id}` | 更新渠道参数（priority/enabled/address/secret） |
| DELETE | `/api/channels/{id}` | 删除渠道并清理凭据 |
| POST | `/api/channels/{id}/probe` | 手动触发连通性探测 |

### 创建渠道请求体

```json
{
  "type": "ssh",
  "address": "10.0.0.1:22",
  "auth_mode": "password",
  "username": "root",
  "secret": "mypassword",
  "priority": 100,
  "enabled": true
}
```

`type` 可选值：`ssh`、`wac`、`baota`、`1panel`、`prometheus`、`snmp`、`winrm`、`vsphere`、`pve`

`auth_mode` 按 type 可选值：
- SSH：`password`、`private_key`、`generated_key`
- WAC：`gateway`
- 宝塔：`api_key`、`gateway`
- 1Panel：`api_key`
- Prometheus：`none`、`basic`、`bearer`
- SNMP：`community`、`v3`
- WinRM：`basic`、`ntlm`
- vSphere / PVE：`password`

### 探测响应

```json
{ "ok": true, "os": "linux", "host": "my-host" }
// 失败时
{ "ok": false, "error": "unreachable", "detail": "..." }
```

---

## 监控数据

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/metrics?host_uuid=xx&duration=1h&limit=300` | 查询监控样本 |

查询参数：
- `host_uuid`：主机 UUID（可选，不传则返回空）
- `duration`：时间范围（`1h`/`6h`/`24h`，默认 `1h`）
- `limit`：最大返回条数（默认 300）

响应为 `MetricSample` 数组，按 `timestamp` 升序。

---

## 任务管理

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/tasks` | 列出当前租户任务 |
| POST | `/api/tasks` | 创建任务 `{host_id, type, command, timeout_sec}` |
| GET | `/api/tasks/{id}` | 任务详情 |
| PUT | `/api/tasks/{id}` | 取消/更新任务 |
| DELETE | `/api/tasks/{id}` | 删除任务 |

任务类型：`shell`、`restart`、`upgrade`

---

## 告警

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/alerts` | 告警列表 |
| GET | `/api/alerts/{id}` | 告警详情 |
| PUT | `/api/alerts/{id}` | 确认/静默告警 `{acknowledged, silenced_until}` |
| GET | `/api/alert-rules` | 规则列表（admin） |
| POST | `/api/alert-rules` | 创建规则（admin） |
| PUT | `/api/alert-rules/{id}` | 更新规则（admin） |
| DELETE | `/api/alert-rules/{id}` | 删除规则（admin） |

告警规则字段：
```json
{
  "name": "CPU 过高",
  "metric": "cpu_percent",
  "operator": "gt",
  "threshold": 90.0,
  "level": "warning",
  "enabled": true
}
```

`operator` 可选：`gt`、`gte`、`lt`、`lte`
`level` 可选：`info`、`warning`、`critical`

---

## 租户与用户

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/tenants` | 租户列表（admin） |
| POST | `/api/tenants` | 创建租户（admin） |
| GET | `/api/users` | 当前租户用户列表 |
| POST | `/api/users` | 创建用户 |
| GET | `/api/users/{id}` | 用户详情 |
| PUT | `/api/users/{id}` | 更新用户 |
| DELETE | `/api/users/{id}` | 删除用户 |

---

## Agent Token

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/agent-tokens` | Token 列表（admin） |
| POST | `/api/agent-tokens` | 创建 Token |
| GET | `/api/agent-tokens/{id}` | Token 详情 |
| POST | `/api/agent-tokens/{id}/revoke` | 吊销 Token |
| DELETE | `/api/agent-tokens/{id}` | 删除 Token |

---

## 审计日志

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/audit-logs` | 日志列表（admin） |

---

## 系统设置

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/settings` | 设置列表 |
| PUT | `/api/settings` | 批量更新设置 `{key: value}` |

---

## 健康检查与就绪探针

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/health` | 无需认证，返回 `{"status":"running","db":"ok","version":"...","uptime_sec":123}` |
| GET | `/api/ready` | 无需认证，K8s readiness 探针。DB 可用返回 `200 {"status":"ready"}`，否则 `503` |
| GET | `/metrics` | Prometheus 自监控指标（无需认证） |

---

## 安全中间件

生产环境（`server.mode: release`）自动启用：

| 中间件 | 作用 |
|--------|------|
| CORS | `allowed_origins` 白名单模式；空时通配（开发模式） |
| SecurityHeaders | `X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`X-XSS-Protection`、`Referrer-Policy`、TLS 时 `HSTS` |
| RequestBodyLimit | POST/PUT/PATCH 请求体上限（默认 10MB，`server.max_request_body_bytes` 可调） |
| Recovery | panic 捕获，返回 500 并记录堆栈，服务不崩溃 |

---

## 错误格式

所有错误响应统一格式：
```json
{ "error": "错误描述" }
```

HTTP 状态码：
- `400` — 请求参数无效
- `401` — 未认证或 Token 过期
- `403` — 角色不足
- `404` — 资源不存在
- `409` — 冲突（如同类型渠道已启用）
- `503` — 凭据服务不可用（未配置 credential_key）
- `500` — 服务端内部错误

---

## WebSSH 终端

浏览器内 SSH 终端，通过 WebSocket 代理到目标主机的 SSH 服务。

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/hosts/{uuid}/ssh` | WebSocket 升级，建立 SSH 连接 |

客户端需通过 WebSocket URL 传递 JWT token：
```javascript
const ws = new WebSocket(`/api/hosts/${uuid}/ssh?token=${token}`);
ws.send(JSON.stringify({ width: 80, height: 24 })); // 首条消息：终端尺寸
```

终端输入通过 BinaryMessage 发送，输出通过 BinaryMessage 接收。支持终端 resize（发送 `{type: "resize", width, height}`）。

前置条件：
- 主机配置了 `type=ssh` 的采集渠道
- 凭证已加密存储（AES-256-GCM）
- 用户已认证

---

## 文件管理（SFTP）

通过 SFTP 协议管理远程主机文件。所有接口需 admin 角色。

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/hosts/{uuid}/files?path=/` | 列出目录 |
| GET | `/api/hosts/{uuid}/files/download?path=/etc/hosts` | 下载文件 |
| POST | `/api/hosts/{uuid}/files/upload` | 上传文件（multipart，最大 64MB） |
| POST | `/api/hosts/{uuid}/files/mkdir` | 创建目录 `{path}` |
| POST | `/api/hosts/{uuid}/files/rename` | 重命名 `{old_path, new_path}` |
| DELETE | `/api/hosts/{uuid}/files?path=/tmp/xxx` | 删除文件或空目录 |

文件列表响应：
```json
{
  "path": "/",
  "files": [
    {"name": "etc", "path": "/etc", "size": 0, "is_dir": true, "mode": "drwxr-xr-x", "mod_time": "2026-09-01 12:00:00"}
  ],
  "count": 1
}
```

---

## 告警工程化

### 抑制规则

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/alert-suppressions` | 列表（admin） |
| POST | `/api/alert-suppressions` | 创建（admin） |
| PUT | `/api/alert-suppressions/:id` | 更新（admin） |
| DELETE | `/api/alert-suppressions/:id` | 删除（admin） |

抑制规则字段：
```json
{
  "name": "CPU 告警静默30分钟",
  "host_id": 0,
  "metric": "cpu",
  "level": "warning",
  "window_minutes": 30,
  "enabled": true
}
```
- `host_id=0` 表示全局抑制
- 同一主机+指标+级别在窗口内只产生一条告警

### 静默规则

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/alert-silences` | 列表（admin） |
| POST | `/api/alert-silences` | 创建（admin） |
| PUT | `/api/alert-silences/:id` | 更新（admin） |
| DELETE | `/api/alert-silences/:id` | 删除（admin） |

静默规则字段：
```json
{
  "name": "维护窗口静默",
  "host_id": 0,
  "label_key": "",
  "label_value": "",
  "level": "warning",
  "start_at": "2026-09-04T10:00:00Z",
  "end_at": "2026-09-04T12:00:00Z"
}
```

### 升级规则

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/alert-escalations` | 列表（admin） |
| POST | `/api/alert-escalations` | 创建（admin） |
| PUT | `/api/alert-escalations/:id` | 更新（admin） |
| DELETE | `/api/alert-escalations/:id` | 删除（admin） |

升级规则字段：
```json
{
  "name": "Warning 升级 Critical",
  "trigger_level": "warning",
  "notify_after_min": 60,
  "retry_count": 3,
  "enabled": true
}
```
- 未确认告警超过 `notify_after_min` 分钟后自动升级为 critical
- 每轮检查最多重试 `retry_count` 次

---

## ESXi vSphere 采集

### 渠道配置

创建渠道时 `type=vsphere`：
```json
{
  "type": "vsphere",
  "address": "vcenter.example.com",
  "auth_mode": "password",
  "username": "administrator@vsphere.local",
  "secret": "username:password",
  "priority": 50
}
```

采集指标：
- ESXi 主机 CPU 使用率（平均值）
- ESXi 主机内存使用率
- VM 数量（按电源状态分类）
- Datastore 空间（总量/可用量）

---

## MCP 工具接口

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/mcp/tools` | 工具定义列表（admin） |
| POST | `/api/mcp/propose` | AI 提交工具调用，返回审批或结果 |
| GET | `/api/mcp/approvals` | 待审批列表 |
| POST | `/api/mcp/approvals/:id/approve` | 批准（admin） |
| POST | `/api/mcp/approvals/:id/reject` | 拒绝 |

**安全机制：**
- `execute_command` 等危险操作必须经过人工审批
- 审批前进行危险命令检测（`rm -rf`, `dd`, 管道注入等）
- 仅 admin 可批准工具调用
- 参数净化：`service` 只允许字母数字，`log_path` 防止路径穿越

---

## 平台自监控

| Method | Path | 说明 |
|--------|------|------|
| GET | `/metrics` | Prometheus 格式指标（无需认证） |

响应示例：
```
# HELP msmp_process_uptime_seconds 服务器运行时间（秒）
msmp_process_uptime_seconds 3600.50
# HELP msmp_requests_total 总请求数
msmp_requests_total 12345
# HELP msmp_errors_total 总错误请求数
msmp_errors_total 23
# HELP msmp_hosts_total 主机总数
msmp_hosts_total 42
# HELP msmp_agents_total 在线 Agent 数
msmp_agents_total 38
```

---

## 可用性探测

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/probes/types` | 当前可执行探测类型、配置字段和驱动（admin/member） |
| GET | `/api/probes` | 列出探测任务（admin/member） |
| POST | `/api/probes` | 创建探测任务 |
| PUT | `/api/probes/{id}` | 更新探测任务 |
| DELETE | `/api/probes/{id}` | 删除探测任务 |
| POST | `/api/probes/{id}/run` | 手动执行一次探测 |

创建请求体：
```json
{ "name": "Google DNS", "target": "https://www.google.com", "type": "http", "interval_sec": 60, "timeout_sec": 10 }
```

`type` 使用类型目录返回的 `probe_type`，`https` 兼容已有 HTTP 探测。插件的配置项放在 `config` 字符串键值对象中。例如 Blackbox 使用 `{"exporter_url":"http://exporter:9115/probe","module":"http_2xx"}`。

`alert_enabled` 默认为 false。开启后，定时任务的两次连续失败触发故障通知，首次恢复时触发恢复通知。执行错误记录为 `error`，不视为一次目标故障。

探测列表返回最近的 `last_status`、`last_latency_ms`、`last_run_at` 和 `last_error`。管理员可在定时任务中设置运行频率。

---

## 虚拟化备份探测

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/backup-targets` | 当前租户已启用 PVE 或 vSphere 渠道的主机（admin） |
| GET / POST | `/api/backup-policies` | 列出或创建本租户的备份检查策略（admin） |
| GET / PUT / DELETE | `/api/backup-policies/{id}` | 读取、更新或删除策略（admin） |
| POST | `/api/backup-policies/{id}/run` | 按已保存的策略立即检查，返回该次运行记录（admin） |
| GET | `/api/backup-policies/{id}/history` | 读取最近 30 次检查与报告（admin） |
| GET / POST | `/api/backup-policies/{id}/drills` | 读取最近 30 条或添加恢复演练记录（admin） |
| GET | `/api/alerts?source=backup&ack=false` | 筛选未认领、未恢复的备份告警（admin） |
| GET | `/api/alerts/{id}/deliveries` | 查看该备份告警的异常和恢复通知投递结果（admin） |
| GET | `/api/hosts/{uuid}/backup-probe?platform=pve&max_age_hours=24` | 读取虚拟机和容器的备份证据（admin） |

平台可取 `pve` 或 `vsphere`。时限为 1 至 8760 小时，默认 24。响应提供 `checked_at`、`source`、`warnings` 和 `items`。每个对象返回 `fresh`、`stale`、`missing` 或 `unknown`，有可识别证据时还提供 `last_backup_at` 与 `evidence`。平台连接或权限错误可能返回 502，超时返回 504。

策略立即检查无需请求体。成功保存运行记录时返回 201，记录的 `status` 为 `success` 或 `error`，分别携带报告或失败原因。`trigger` 区分 `manual` 和 `scheduled`，较早的记录可能没有此字段。运行期间修改备份时限或删除策略会返回 409。手动检查更新策略的历史和健康概览，定时检查负责评估备份告警。

策略查询附带 `schedule`，包括 `status`、关联任务和最近到期时间。状态可为 `unconfigured`、`paused`、`waiting`、`running`、`overdue`、`interrupted`、`failed` 或 `ready`。策略还可返回 `last_drill`，包含最近演练时间和结果。新增演练提交 `performed_at`（RFC3339）、`result`（`passed` 或 `failed`）和 `evidence`。

## 主机分组和探测诊断

| Method | Path | 说明 |
|--------|------|------|
| GET / POST | `/api/host-groups` | 本租户分组列表，管理员可创建 |
| GET / PUT / DELETE | `/api/host-groups/{id}` | 本租户分组详情，管理员可编辑或删除 |
| PUT | `/api/host-groups/assign` | 管理员提交 `host_ids` 和 `group_id`，分组 ID 为 `null` 时解除分组 |
| GET | `/api/plugins/probe-diagnostics` | 当前节点的清单加载结果和节点目录指纹（admin） |

`/api/hosts`、`/api/alerts`、`/api/alert-stats` 和 `/api/backup-policies` 支持可选的 `group_id`。传 `ungrouped` 查询未分组的主机及其数据。已有主机详情按租户授权。

## 定时任务（Cron）

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/cron-jobs` | 列出定时任务（admin） |
| POST | `/api/cron-jobs` | 创建定时任务 |
| GET | `/api/cron-jobs/{id}` | 查看定时任务 |
| PUT | `/api/cron-jobs/{id}` | 更新定时任务 |
| DELETE | `/api/cron-jobs/{id}` | 删除定时任务 |
| POST | `/api/cron-jobs/{id}/run` | 立即执行一次并返回更新后的任务 |
| GET | `/api/cron-jobs/{id}/logs` | 返回最近 30 条执行记录，最新在前 |

定时任务通过 `target_type` 和 `target_id` 绑定同一租户的可用性探测（`probe`）或备份策略（`backup`）。下面是可用性探测的配置示例。

```json
{ "name": "首页健康检查", "expression": "CRON_TZ=Asia/Shanghai 0 30 8 * * *", "target_type": "probe", "target_id": 1, "enabled": true }
```

表达式的六个字段依次为秒、分、时、日、月、周。默认时区为 UTC，示例为北京时间每天 08:30。
暂停任务可通过手动执行运行一次，手动运行保留原计划。任务返回 `last_status`、`last_error`、`last_run_at` 与 `next_run_at`。探测未通过时，已完成的执行返回 HTTP 200 并记录 `last_status: "failed"`。
集群在数据库中领取同一次计划。服务恢复后，待执行的过期计划合并执行一次。若节点在领取后崩溃，任务会在租约过期后继续执行下一次计划。

---

## 主机资产清单

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/hosts/{uuid}/assets/processes` | 进程清单（分页 limit/offset） |
| GET | `/api/hosts/{uuid}/assets/ports` | 监听端口清单 |
| GET | `/api/hosts/{uuid}/assets/packages?keyword=xxx` | 软件包清单（支持搜索） |

---

## WebSSH 会话录制

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/sessions` | 列出所有会话录制文件（admin） |
| GET | `/api/sessions/{filename}` | 下载录制文件内容（admin） |
| DELETE | `/api/sessions/{filename}` | 删除录制文件（admin） |

录制文件保存路径：`data/sessions/{timestamp}_user{uid}_host{hid}_{random}.log`

---

## 系统维护

| Method | Path | 说明 |
|--------|------|------|
| POST | `/api/maintenance/downsample` | 手动触发时序数据降采样（admin） |
| POST | `/api/maintenance/flush-caches` | 清理主机内存缓存（admin） |

---

## 安全配置（config.yaml）

```yaml
security:
  credentialkey: "..."        # AES-256-GCM 密钥（必填）
  ip_allowlist:               # IP 白名单（支持 CIDR，为空=不限制）
    - "127.0.0.1"
    - "10.0.0.0/8"
  allowed_origins:            # WebSocket Origin 白名单（空=开发模式放行）
    - "http://localhost:5173"
  max_login_attempts: 5       # 登录失败最大次数
  login_lockout_sec: 600      # 锁定时长（秒）
  rate_limit_per_min: 0       # 登录速率限制（次/分钟，0=不限）
  pve_insecure_verify: true   # PVE TLS 证书校验（实验室建议 true）

retention:
  raw_retention_days: 90      # 原始指标保留天数
  downsample_at_days: 7       # 超过此天数的原始数据降采样
  downsample_interval: 5      # 降采样粒度（分钟）
```

---

## 虚拟化管理（PVE / vSphere）

虚拟化管理接口均需 admin 角色 + 对应渠道（pve/vsphere）已配置。

### PVE 快照管理

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/hosts/{uuid}/pve/snapshots?node=&vmtype=&vmid=` | 列出快照 |
| POST | `/api/hosts/{uuid}/pve/snapshots` | 创建快照 `{node, vmtype, vmid, name, description}` |
| DELETE | `/api/hosts/{uuid}/pve/snapshots?node=&vmtype=&vmid=&snap_name=` | 删除快照 |
| POST | `/api/hosts/{uuid}/pve/snapshots/rollback` | 回滚 `{node, vmtype, vmid, snap_name}` |

### PVE 备份

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/hosts/{uuid}/pve/backups` | 备份任务 + 最近运行状态 |
| GET | `/api/hosts/{uuid}/pve/backups/content?node=&storage=` | 备份文件列表 |

### PVE 其他

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/hosts/{uuid}/pve/guest?node=&vmtype=&vmid=` | 虚拟机/容器详情（配置 + 实时资源） |
| GET | `/api/hosts/{uuid}/pve/networks` | 节点网络配置（网桥/bond/vlan） |
| GET | `/api/hosts/{uuid}/pve/cluster` | 集群聚合资源（节点/VM/容器/存储） |

### vSphere 快照管理

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/hosts/{uuid}/vsphere/vms/{name}/snapshots` | 列出快照 |
| POST | `/api/hosts/{uuid}/vsphere/vms/{name}/snapshots` | 创建 `{name, description}` |
| DELETE | `/api/hosts/{uuid}/vsphere/vms/{name}/snapshots?snap_name=` | 删除快照 |
| POST | `/api/hosts/{uuid}/vsphere/vms/{name}/snapshots/rollback` | 回滚 `{snap_name}` |

### vSphere 网络

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/hosts/{uuid}/vsphere/networks` | 端口组 / 分布式端口组列表 |

## 插件管理

统一插件框架，将通知（notifier）、采集（collector）、探测（probe）三类能力纳入插件视图。**权限**: 全部需 `admin` 角色。

| Method | Path | 说明 |
|--------|------|------|
| GET | `/api/plugins` | 列出内置集成和已加载的探测清单（含配置项 schema） |
| GET | `/api/plugins/instances` | 当前租户的通知插件实例列表（敏感项掩码） |
| POST | `/api/plugins/instances` | 创建通知实例 `{plugin_id, name, config, enabled?}` |
| PUT | `/api/plugins/instances/{id}` | 更新实例 `{name?, config?, enabled?}` |
| DELETE | `/api/plugins/instances/{id}` | 软删除实例 |
| POST | `/api/plugins/instances/{id}/test` | 发送测试通知，返回 `{ok, error?}` |

### 内置通知插件

| plugin_id | 渠道 | 关键配置 |
|-----------|------|----------|
| `notify-webhook` | 通用 Webhook | `url`* |
| `notify-dingtalk` | 钉钉群机器人 | `access_token`*、`secret`*、`keyword` |
| `notify-feishu` | 飞书群机器人 | `webhook_url`*、`secret`* |
| `notify-wecom` | 企业微信群机器人 | `webhook_key`* |
| `notify-smtp` | 邮件 SMTP | `host`、`port`、`username`、`password`*、`from`、`to` |
| `notify-slack` | Slack Incoming Webhook | `webhook_url`* |

带 `*` 字段为敏感项：落库加密（AES-GCM），响应掩码返回 `******`。编辑时敏感字段传掩码值即保留原值。

### 通知插件实例请求体示例

```json
{
  "plugin_id": "notify-dingtalk",
  "name": "运维告警群",
  "config": {
    "access_token": "xxx",
    "secret": "SECxxx",
    "keyword": "告警"
  },
  "enabled": true
}
```
