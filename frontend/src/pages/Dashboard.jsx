import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Alert, Button, Card, Col, List, Row, Space, Table, Tag, Typography } from 'antd';
import {
  DesktopOutlined,
  CloseCircleOutlined,
  WarningOutlined,
  ClusterOutlined,
  AlertOutlined,
  ArrowRightOutlined,
  DatabaseOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import ReactECharts from 'echarts-for-react';
import dayjs from 'dayjs';
import { Link } from 'react-router-dom';
import client from '../api/client';
import BackupSchedule, { needsScheduleAttention } from '../components/BackupSchedule';
import { HostGroupFilter, useHostGroupFilter, useHostGroups, withHostGroup } from '../components/HostGroups';
import { useAuthStore } from '../store/auth';
import { useThemeStore } from '../store/theme';
import { exportCSV } from '../utils/format';
import './dashboard.css';

const { Text } = Typography;

// ── 常量 ────────────────────────────────────────────────────────────────────
const STATUS_META = {
  online: { label: '在线', color: '#52c41a' },
  pending: { label: '待接入', color: '#faad14' },
  offline: { label: '离线', color: '#ff4d4f' },
};

const OS_COLORS = ['#667eea', '#764ba2', '#52c41a', '#faad14', '#ff4d4f', '#1890ff', '#13c2c2'];

const ALERT_FILTER = '/alerts?ack=false';
const BACKUP_ALERT_FILTER = '/alerts?source=backup&ack=false';

const HOST_SAMPLE_LIMIT = 100;
const LEVEL_META = {
  critical: { label: '严重', color: 'red' },
  warning: { label: '警告', color: 'orange' },
  info: { label: '信息', color: 'blue' },
};

const HOST_COLUMNS = [
  { title: '主机名', dataIndex: 'hostname', key: 'hostname', render: (name, host) => <Link to={`/hosts/${encodeURIComponent(host.uuid)}`}>{name || host.uuid}</Link> },
  { title: '操作系统', dataIndex: 'os', key: 'os' },
  { title: 'IP', dataIndex: 'ip', key: 'ip' },
  {
    title: '状态', dataIndex: 'status', key: 'status',
    render: (status) => <span><i aria-hidden="true" className={`status-dot ${status}`} />{STATUS_META[status]?.label || status}</span>,
  },
];

const EXPORT_COLUMNS = [
  { title: '主机名', dataIndex: 'hostname' },
  { title: '操作系统', dataIndex: 'os' },
  { title: 'IP', dataIndex: 'ip' },
  { title: 'CPU', dataIndex: 'cpu_model' },
  { title: '内存(B)', dataIndex: 'memory_total' },
  { title: '状态', dataIndex: 'status' },
];

// ── 工具函数 ────────────────────────────────────────────────────────────────
// 环形图统一配置：中心总数 + 外部标签（名称 + 百分比），适配明暗主题
function buildPieOption(title, data, dark) {
  const total = data.reduce((s, d) => s + (d.value || 0), 0);
  const hasData = total > 0;
  const cTitle = dark ? 'rgba(255,255,255,0.9)' : 'rgba(0,0,0,0.78)';
  const cText = dark ? 'rgba(255,255,255,0.7)' : 'rgba(0,0,0,0.65)';
  const cLine = dark ? 'rgba(255,255,255,0.25)' : 'rgba(0,0,0,0.3)';
  const cBorder = dark ? 'rgba(22,22,28,0.9)' : '#fff';
  return {
    animation: false,
    title: { text: title, left: 'center', top: 0, textStyle: { fontSize: 14, fontWeight: 600, color: cTitle } },
    tooltip: { trigger: 'item', formatter: '{b}: {c}（{d}%）' },
    legend: {
      bottom: 0, left: 'center', icon: 'circle',
      itemWidth: 10, itemHeight: 10, itemGap: 16,
      textStyle: { fontSize: 12, color: cText },
    },
    series: [{
      type: 'pie',
      radius: ['36%', '50%'],
      center: ['50%', '53%'],
      avoidLabelOverlap: true,
      padAngle: 2,
      itemStyle: { borderRadius: 6, borderColor: cBorder, borderWidth: 2 },
      label: { show: hasData, formatter: '{b} {d}%', fontSize: 11, color: cText },
      labelLine: { length: 10, length2: 6, lineStyle: { color: cLine } },
      emphasis: {
        scaleSize: 6,
        itemStyle: { shadowBlur: 12, shadowColor: 'rgba(0,0,0,0.25)' },
        label: { fontSize: 12, fontWeight: 600, color: cTitle },
      },
      data: hasData
        ? data
        : [{ name: '暂无数据', value: 1, itemStyle: { color: dark ? 'rgba(255,255,255,0.08)' : '#e8e8e8' } }],
    }],
    graphic: hasData ? {
      type: 'text', left: 'center', top: '48%',
      style: { text: String(total), textAlign: 'center', fontSize: 22, fontWeight: 700, fill: cTitle },
    } : undefined,
  };
}

function BackupSummary({ policies, loading, error }) {
  const failed = (policy) => Boolean(policy.last_error) || policy.last_status === 'error';
  const priority = (policy) => {
    const result = policy.last_counts;
    if (result?.stale || result?.missing) return 0;
    if (failed(policy) || result?.unknown || needsScheduleAttention(policy.schedule)) return 1;
    return 2;
  };
  const recent = [...(policies ?? [])]
    .sort((a, b) => priority(a) - priority(b) || (b.last_checked_at || '').localeCompare(a.last_checked_at || ''))
    .slice(0, 4);
  return (
    <Card className="duty-panel" title={<><DatabaseOutlined /> 备份健康</>} extra={<Link to="/backup-probes">备份策略 <ArrowRightOutlined /></Link>}>
      <List
        className="duty-list"
        dataSource={recent}
        renderItem={(policy) => {
          const result = policy.last_counts;
          return (
            <List.Item className="duty-row">
              <div className="duty-item">
                <Link className="duty-item-title" to={`/backup-probes?policy=${policy.id}`}>{policy.name}</Link>
                <Text type="secondary" className="duty-item-details">
                  {policy.last_checked_at
                    ? `${dayjs(policy.last_checked_at).format('MM-DD HH:mm')} · 时限 ${policy.max_age_hours} 小时`
                    : '等待首次检查'}
                </Text>
              </div>
              <Space size={4} wrap className="duty-tags">
                <BackupSchedule policy={policy} />
                {failed(policy) && <Tag color="orange">读取失败</Tag>}
                {Boolean(result?.stale) && <Tag color="orange">{result.stale} 超时</Tag>}
                {Boolean(result?.missing) && <Tag color="red">{result.missing} 缺失</Tag>}
                {Boolean(result?.unknown) && <Tag>{result.unknown} 无法确认</Tag>}
                {result && !result.stale && !result.missing && !result.unknown &&
                  (result.fresh ? <Tag color="green">{result.fresh} 时限内</Tag> : <Tag>无可检查对象</Tag>)}
              </Space>
            </List.Item>
          );
        }}
        locale={{ emptyText: <Text type="secondary">{!policies && error ? '备份策略暂不可用' : !policies && loading ? '正在读取备份策略…' : '尚未配置备份策略'}</Text> }}
      />
    </Card>
  );
}

function DutyDashboard({ isAdmin, group, setGroup }) {
  const { groups, error: groupError } = useHostGroups();
  const dark = useThemeStore((state) => state.dark);
  const [data, setData] = useState({});
  const [errors, setErrors] = useState([]);
  const [refreshedAt, setRefreshedAt] = useState(null);
  const [refreshing, setRefreshing] = useState(true);
  const inFlight = useRef(null);

  const refresh = useCallback(async () => {
    if (inFlight.current) return;
    const controller = new AbortController();
    inFlight.current = controller;
    setRefreshing(true);

    const get = (path, params) => client.request('GET', path, {
      params: { ...params, group_id: group }, signal: controller.signal,
    });
    const sources = [
      ['hosts', '主机', get('/hosts', { page_size: HOST_SAMPLE_LIMIT })],
      ['online', '在线主机', get('/hosts', { status: 'online', page_size: 1 })],
      ['pending', '待接入主机', get('/hosts', { status: 'pending', page_size: 1 })],
      ['offline', '离线主机', get('/hosts', { status: 'offline', page_size: 1 })],
      ['alerts', '未确认告警', get('/alerts', { ack: false, page_size: 5 })],
    ];
    if (isAdmin) {
      sources.push(
        ['backupAlerts', '备份告警', get('/alerts', { source: 'backup', ack: false, page_size: 1 })],
        ['policies', '备份策略', get('/backup-policies')],
      );
    }

    try {
      const results = await Promise.allSettled(sources.map((source) => source[2]));
      if (controller.signal.aborted) return;
      const updates = {};
      const failures = [];
      results.forEach((result, index) => {
        const [key, label] = sources[index];
        if (result.status === 'fulfilled') updates[key] = result.value;
        else failures.push({ key, label });
      });
      setData((previous) => ({ ...previous, ...updates }));
      setErrors(failures);
      if (failures.length === 0) setRefreshedAt(new Date());
      setRefreshing(false);
    } finally {
      if (inFlight.current === controller) inFlight.current = null;
    }
  }, [isAdmin, group]);

  useEffect(() => {
    refresh();
    const timer = setInterval(refresh, 30_000);
    return () => {
      clearInterval(timer);
      inFlight.current?.abort();
      inFlight.current = null;
    };
  }, [refresh]);

  const hosts = data.hosts?.data;
  const recentAlerts = data.alerts?.data;
  const statusOption = useMemo(() => {
    const distribution = Object.entries(STATUS_META).map(([key, status]) => ({
      name: status.label,
      value: data[key]?.total,
      itemStyle: { color: status.color },
    }));
    return buildPieOption('主机状态分布', distribution.every(({ value }) => Number.isFinite(value)) ? distribution : [], dark);
  }, [data.online, data.pending, data.offline, dark]);

  const osOption = useMemo(() => {
    const distribution = new Map();
    for (const host of hosts || []) {
      const name = host.os || '未知';
      distribution.set(name, (distribution.get(name) ?? 0) + 1);
    }
    return buildPieOption('近期主机操作系统分布',
      [...distribution].map(([name, value], i) => ({ name, value, itemStyle: { color: OS_COLORS[i % OS_COLORS.length] } })),
      dark);
  }, [hosts, dark]);

  const summaries = [
    { label: '待确认告警', value: data.alerts?.total, icon: AlertOutlined, to: ALERT_FILTER, tone: 'warning' },
    ...(isAdmin ? [{ label: '待确认备份告警', value: data.backupAlerts?.total, icon: DatabaseOutlined, to: BACKUP_ALERT_FILTER, tone: 'backup' }] : []),
    { label: '离线主机', value: data.offline?.total, icon: CloseCircleOutlined, to: '/hosts', tone: 'danger' },
    { label: '在线 / 主机总数', value: data.online && data.hosts ? `${data.online.total} / ${data.hosts.total}` : data.hosts?.total !== undefined ? `— / ${data.hosts.total}` : undefined, icon: DesktopOutlined, to: '/hosts', tone: 'hosts' },
  ];

  return (
    <div className="duty-dashboard">
      <header className="page-header">
        <h1 className="page-title">值班总览</h1>
        <div className="duty-refresh">
          <HostGroupFilter groups={groups} error={groupError} value={group} onChange={setGroup} />
          <Text type="secondary">{refreshedAt ? `上次完整更新 ${dayjs(refreshedAt).format('HH:mm:ss')}` : refreshing ? '正在读取…' : '等待完整更新'}</Text>
          <Button icon={<ReloadOutlined />} loading={refreshing} onClick={refresh}>刷新</Button>
        </div>
      </header>

      {errors.length > 0 && (
        <Alert type="warning" showIcon message={`${errors.map((error) => error.label).join('、')}更新失败。受影响的项目保留上次读取结果。`} />
      )}

      <section aria-label="值班指标" className="duty-summaries">
        {summaries.map(({ label, value, icon: Icon, to, tone }) => (
          <Link className={`duty-summary duty-${tone}`} key={label} to={withHostGroup(to, group)}>
            <div className="duty-summary-caption"><Icon /><span>{label}</span><ArrowRightOutlined /></div>
            <strong className="duty-summary-value">{value ?? '—'}</strong>
          </Link>
        ))}
      </section>

      <div className={`duty-panels${isAdmin ? ' duty-panels-pair' : ''}`}>
        <Card className="duty-panel" title={<><WarningOutlined /> 最近未确认告警</>} extra={<Link to={withHostGroup(ALERT_FILTER, group)}>查看告警 <ArrowRightOutlined /></Link>}>
          <List
            className="duty-list"
            dataSource={recentAlerts || []}
            renderItem={(item) => {
              const level = LEVEL_META[item.level];
              return (
                <List.Item className="duty-row">
                  <Tag color={level?.color}>{item.type === 'backup' ? '备份' : level?.label || item.level}</Tag>
                  <div className="duty-item">
                    <Link className="duty-item-title" to={withHostGroup(item.type === 'backup' ? BACKUP_ALERT_FILTER : ALERT_FILTER, group)}>{item.message}</Link>
                    <Text type="secondary" className="duty-item-details">{dayjs(item.created_at).format('MM-DD HH:mm')}</Text>
                  </div>
                </List.Item>
              );
            }}
            locale={{ emptyText: <Text type="secondary">{!data.alerts && errors.some((error) => error.key === 'alerts') ? '告警暂不可用' : !data.alerts && refreshing ? '正在读取告警…' : '没有待确认告警'}</Text> }}
          />
        </Card>
        {isAdmin && <BackupSummary policies={data.policies} loading={refreshing} error={errors.some((error) => error.key === 'policies')} />}
      </div>

      <Row gutter={[16, 16]} className="duty-charts">
        <Col xs={24} md={12}>
          <Card className="duty-panel">
            <ReactECharts option={statusOption} style={{ height: 250 }} />
          </Card>
        </Col>
        <Col xs={24} md={12}>
          <Card className="duty-panel">
            <ReactECharts option={osOption} style={{ height: 250 }} />
            {hosts && data.hosts.total > hosts.length && <Text type="secondary" className="duty-chart-note">按最近 {hosts.length} 台主机统计，共 {data.hosts.total} 台。</Text>}
          </Card>
        </Col>
      </Row>

      <Card className="duty-panel" title={<><DesktopOutlined /> 最近主机</>}
        extra={<Button onClick={() => exportCSV(hosts, EXPORT_COLUMNS, 'hosts.csv')} disabled={!hosts?.length} icon={<ClusterOutlined />}>导出 CSV</Button>}>
        <Table columns={HOST_COLUMNS} dataSource={hosts?.slice(0, 10)} rowKey="uuid" pagination={false} scroll={{ x: 'max-content' }} size="middle"
          locale={{ emptyText: <Text type="secondary">{errors.some((error) => error.key === 'hosts') ? '主机暂不可用' : !hosts && refreshing ? '正在读取主机…' : '暂无主机'}</Text> }} />
      </Card>
    </div>
  );
}

export default function Dashboard() {
  const user = useAuthStore((state) => state.user);
  const tenant = useAuthStore((state) => state.tenant);
  const [group, setGroup] = useHostGroupFilter();
  return <DutyDashboard key={`${tenant?.id}:${user?.id}:${user?.role}:${group}`}
    isAdmin={user?.role === 'admin'} group={group} setGroup={setGroup} />;
}
