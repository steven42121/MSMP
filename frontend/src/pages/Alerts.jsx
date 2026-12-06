import React, { useEffect, useState, useCallback, useRef } from 'react';
import { Alert, Table, Card, Tag, Space, Select, Button, InputNumber, Popconfirm, message, Typography, Modal, Row, Col, Statistic } from 'antd';
import { ReloadOutlined, AlertOutlined, BellOutlined, PauseOutlined, RobotOutlined, FireOutlined, WarningOutlined, InfoCircleOutlined } from '@ant-design/icons';
import { Link, useSearchParams } from 'react-router-dom';
import { HostGroupFilter, useHostGroups } from '../components/HostGroups';
import dayjs from 'dayjs';
import client from '../api/client';
import { useAuthStore } from '../store/auth';

const { Text } = Typography;

const levelColor = {
  critical: 'red',
  warning: 'orange',
  info: 'blue',
};

const typeLabel = { alert: '告警', error: '错误', offline: '离线', backup: '备份异常' };

const deliveryStates = {
  pending: ['待投递', 'processing'],
  sent: ['已发送', 'success'],
  failed: ['失败', 'error'],
  skipped: ['已跳过', 'default'],
};

function BackupDeliveries({ alert, onClose }) {
  const [data, setData] = useState([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const request = useRef(null);

  const load = useCallback(async () => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setLoading(true);
    setError('');
    try {
      const deliveries = await client.request('GET', `/alerts/${alert.id}/deliveries`, { signal: controller.signal });
      if (!controller.signal.aborted) setData(deliveries || []);
    } catch (e) {
      if (!controller.signal.aborted) setError(e.response?.data?.error || '无法加载投递记录，请刷新重试');
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [alert.id]);

  useEffect(() => {
    load();
    return () => request.current?.abort();
  }, [load]);

  const columns = [
    { title: '渠道', dataIndex: 'channel_name' },
    { title: '事件', dataIndex: 'recovered', render: (recovered) => recovered ? '恢复' : '异常' },
    { title: '状态', dataIndex: 'state', render: (state) => {
      const [label, color] = deliveryStates[state] || ['未知', 'default'];
      return <Tag color={color}>{label}</Tag>;
    } },
    { title: '尝试次数', dataIndex: 'attempts' },
    { title: '结束时间', dataIndex: 'finished_at', render: (at) => at ? dayjs(at).format('YYYY-MM-DD HH:mm:ss') : '—' },
  ];

  return (
    <Modal title={`告警 #${alert.id} 的通知投递`} open onCancel={onClose} width={700}
      footer={<Button icon={<ReloadOutlined />} onClick={load} loading={loading}>刷新</Button>}>
      {error && <Alert type="error" message={error} showIcon style={{ marginBottom: 12 }} />}
      <Table columns={columns} dataSource={data} rowKey="id" size="small" loading={loading}
        scroll={{ x: 440 }} pagination={false} locale={{ emptyText: '暂无投递记录' }} />
    </Modal>
  );
}

function AlertsWorkspace() {
  const isAdmin = useAuthStore((state) => state.user?.role === 'admin');
  const [params, setParams] = useSearchParams();
  const group = params.get('group_id') || '';
  const { groups, error: groupError } = useHostGroups();
  const source = isAdmin && params.get('source') === 'backup' ? 'backup' : '';
  const ackParam = params.get('ack');
  const ack = ackParam === 'true' || ackParam === 'false' ? ackParam : '';
  const [data, setData] = useState([]);
  const [hosts, setHosts] = useState([]);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [level, setLevel] = useState('');
  const [hostID, setHostID] = useState('');
  const request = useRef(null);
  const [analyzing, setAnalyzing] = useState(null);
  const [analysisResult, setAnalysisResult] = useState(null);
  const [analysisVisible, setAnalysisVisible] = useState(false);
  const [stats, setStats] = useState(null);
  const [silenceMinutes, setSilenceMinutes] = useState(60);
  const [deliveryAlert, setDeliveryAlert] = useState(null);

  const setFilter = (key, value) => {
    const next = new URLSearchParams(params);
    if (value) next.set(key, value);
    else next.delete(key);
    setPage(1);
    setParams(next);
  };

  const loadStats = useCallback(async () => {
    try {
      const resp = await client.get()('/alert-stats', { group_id: group });
      setStats(resp);
    } catch (e) {
      setStats(null);
    }
  }, [group]);

  useEffect(() => { loadStats(); }, [loadStats]);

  const handleAnalyze = async (id, hostId) => {
    setAnalyzing(id);
    setAnalysisVisible(true);
    setAnalysisResult(null);
    try {
      const resp = await client.post()( `/ai/analyze-alert/${id}?host_id=${hostId}` );
      setAnalysisResult(resp.analysis || '暂无分析结果');
    } catch (e) {
      setAnalysisResult('分析失败：' + (e.message || '请检查 LLM 配置'));
    } finally {
      setAnalyzing(null);
    }
  };

  const loadHosts = async () => {
    try {
      const resp = await client.get()('/hosts', { params: { page_size: 100 } });
      setHosts(resp.data || []);
    } catch (e) {}
  };

  const load = useCallback(async () => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setLoading(true);
    try {
      const resp = await client.request('GET', '/alerts', {
        params: { page, page_size: pageSize, level, host_id: hostID, ack, source, group_id: group },
        signal: controller.signal,
      });
      if (controller.signal.aborted) return;
      setData(resp.data || []);
      setTotal(resp.total || 0);
      setLoadError('');
    } catch (e) {
      if (controller.signal.aborted) return;
      setData([]);
      setTotal(0);
      setLoadError(e.response?.data?.error || '无法加载告警，请刷新重试');
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [page, pageSize, level, hostID, ack, source, group]);

  useEffect(() => { loadHosts(); }, []);
  useEffect(() => {
    load();
    const timer = setInterval(load, 30000);
    return () => {
      request.current?.abort();
      clearInterval(timer);
    };
  }, [load]);

  const hostMap = {};
  hosts.forEach((h) => { hostMap[h.id] = h; });

  const handleAck = async (id) => {
    try {
      await client.post()(`/alerts/${id}/ack`);
      message.success('已确认');
      load();
      loadStats();
    } catch (e) {
      message.error(e.response?.data?.error || '确认告警失败，请重试');
    }
  };

  const handleSilence = async (id, minutes) => {
    try {
      await client.post()(`/alerts/${id}/silence`, { minutes });
      message.success(`已静音 ${minutes} 分钟`);
      load();
    } catch (e) {}
  };

  const columns = [
    { title: 'ID', dataIndex: 'id', key: 'id', width: 70, render: (v) => <Text type="secondary">{v}</Text> },
    {
      title: '主机', dataIndex: 'host_id', key: 'host',
      render: (id) => {
        const h = hostMap[id];
        return h ? (
          <Space>
            <span style={{ fontWeight: 500 }}>{h.hostname}</span>
            <Text type="secondary" style={{ fontSize: 12 }}>{h.ip}</Text>
          </Space>
          ) : (id ? <Text type="secondary">#{id}</Text> : <Text type="secondary">-</Text>);
      },
    },
    {
      title: '类型', dataIndex: 'type', key: 'type', width: 90,
      render: (v) => <Tag style={{ borderRadius: 4, padding: '1px 8px' }}>{typeLabel[v] || v}</Tag>,
    },
    {
      title: '级别', dataIndex: 'level', key: 'level', width: 80,
      render: (l) => (
        <Tag
          color={levelColor[l]}
          style={{ borderRadius: 4, padding: '2px 8px', fontWeight: 600, textTransform: 'uppercase', fontSize: 11 }}
        >
          {l || '-'}
        </Tag>
      ),
    },
    {
      title: '消息', dataIndex: 'message', key: 'message',
      render: (v) => (
        <Text ellipsis={{ tooltip: v }} style={{ maxWidth: 360, display: 'block' }}>{v || '-'}</Text>
      ),
    },
    {
      title: '状态', dataIndex: 'acknowledged', key: 'acknowledged', width: 100,
      render: (v, r) => {
        if (r.resolved_at) {
          return <Tag color="green" title={`恢复于 ${dayjs(r.resolved_at).format('YYYY-MM-DD HH:mm:ss')}`}>已恢复</Tag>;
        }
        if (v) {
          if (r.type === 'backup') {
            const operator = r.acknowledged_by ? `用户 #${r.acknowledged_by}` : '';
            const time = r.acknowledged_at ? dayjs(r.acknowledged_at).format('YYYY-MM-DD HH:mm:ss') : '';
            return <Tag color="blue" title={[operator, time].filter(Boolean).join(' · ')}>已认领</Tag>;
          }
          return <Tag color="green" style={{ borderRadius: 4, padding: '2px 8px' }}>已确认</Tag>;
        }
        if (r.silenced_until) return <Tag color="orange" style={{ borderRadius: 4, padding: '2px 8px' }}>静音中</Tag>;
        return <Tag color="red" style={{ borderRadius: 4, padding: '2px 8px' }}>未处理</Tag>;
      },
    },
    {
      title: '时间', dataIndex: 'created_at', key: 'created_at', width: 170,
      render: (t) => (
        <Space direction="vertical" size={0}>
          <Text style={{ fontSize: 12 }}>{dayjs(t).format('YYYY-MM-DD')}</Text>
          <Text type="secondary" style={{ fontSize: 11 }}>{dayjs(t).format('HH:mm:ss')}</Text>
        </Space>
      ),
    },
    {
      title: '操作', key: 'action', width: 120,
      render: (_, r) => (
        <Space size={4} wrap>
          {!r.acknowledged && !r.resolved_at && (
            <Popconfirm title={r.type === 'backup' ? '认领该备份事件？' : '确认该告警？'} onConfirm={() => handleAck(r.id)}>
              <Button type="link" size="small" icon={<AlertOutlined />}>{r.type === 'backup' ? '认领' : '确认'}</Button>
            </Popconfirm>
          )}
          {r.type === 'backup' ? (
            isAdmin && (
              <>
                {r.backup_policy_id && <Link to={`/backup-probes?policy=${r.backup_policy_id}`}>查看备份</Link>}
                <Button type="link" size="small" onClick={() => setDeliveryAlert(r)}>通知投递</Button>
              </>
            )
          ) : (
            <>
              <Popconfirm
                title={
                  <Space direction="vertical" size={6}>
                    <span>静音多少分钟？</span>
                    <InputNumber min={1} max={525600} value={silenceMinutes}
                      onChange={(v) => setSilenceMinutes(v || 60)}
                      style={{ width: 100 }} addonAfter="分钟" />
                  </Space>
                }
                icon={null}
                onConfirm={() => handleSilence(r.id, silenceMinutes)}
              >
                <Button type="link" size="small" icon={<PauseOutlined />}
                  onClick={() => setSilenceMinutes(60)}>静音</Button>
              </Popconfirm>
              <Button
                type="link"
                size="small"
                icon={<RobotOutlined />}
                loading={analyzing === r.id}
                onClick={() => handleAnalyze(r.id, r.host_id)}
              >
                AI 分析
              </Button>
            </>
          )}
        </Space>
      ),
    },
  ];

  return (
    <div>
      {/* 告警统计面板 */}
      {stats && !source && (
        <Row gutter={[16, 16]} style={{ marginBottom: 16 }}>
          <Col xs={12} sm={8} md={6}>
            <Card className="liquid-glass" style={{ borderRadius: 12, border: 'none' }}>
              <Statistic
                title={<Space><FireOutlined style={{ color: '#ff4d4f' }} />严重告警</Space>}
                value={stats.by_level?.critical || 0}
                valueStyle={{ color: '#ff4d4f' }}
                prefix={<FireOutlined />}
              />
            </Card>
          </Col>
          <Col xs={12} sm={8} md={6}>
            <Card className="liquid-glass" style={{ borderRadius: 12, border: 'none' }}>
              <Statistic
                title={<Space><WarningOutlined style={{ color: '#faad14' }} />警告</Space>}
                value={stats.by_level?.warning || 0}
                valueStyle={{ color: '#faad14' }}
                prefix={<WarningOutlined />}
              />
            </Card>
          </Col>
          <Col xs={12} sm={8} md={6}>
            <Card className="liquid-glass" style={{ borderRadius: 12, border: 'none' }}>
              <Statistic
                title={<Space><InfoCircleOutlined style={{ color: '#1890ff' }} />信息</Space>}
                value={stats.by_level?.info || 0}
                valueStyle={{ color: '#1890ff' }}
                prefix={<InfoCircleOutlined />}
              />
            </Card>
          </Col>
          <Col xs={12} sm={8} md={6}>
            <Card className="liquid-glass" style={{ borderRadius: 12, border: 'none' }}>
              <Statistic
                title="未确认"
                value={stats.unacknowledged || 0}
                valueStyle={{ color: '#722ed1' }}
                suffix={<BellOutlined />}
              />
            </Card>
          </Col>
        </Row>
      )}

      <Card className="liquid-glass" style={{ marginBottom: 16, borderRadius: 16, border: 'none' }}>
        <Space wrap size={12} className="filter-bar">
          {isAdmin && (
            <Select
              aria-label="告警来源"
              placeholder="全部来源"
              allowClear
              style={{ width: 140 }}
              value={source || undefined}
              onChange={(value) => setFilter('source', value)}
              options={[{ value: 'backup', label: '备份探测' }]}
            />
          )}
          <Select
            placeholder="级别筛选"
            allowClear
            style={{ width: 130 }}
            value={level || undefined}
            onChange={(v) => { setLevel(v || ''); setPage(1); }}
            options={[
              { value: 'critical', label: '严重' },
              { value: 'warning', label: '警告' },
              { value: 'info', label: '信息' },
            ]}
          />
          <Select
            placeholder="主机筛选"
            allowClear
            showSearch
            optionFilterProp="label"
            style={{ width: 240 }}
            value={hostID || undefined}
            onChange={(v) => { setHostID(v || ''); setPage(1); }}
            options={hosts.filter((h) => !group || String(h.group_id ?? 'ungrouped') === group)
              .map((h) => ({ value: String(h.id), label: `${h.hostname} (${h.ip})` }))}
          />
          <HostGroupFilter groups={groups} error={groupError} value={group}
            onChange={(value) => { setHostID(''); setFilter('group_id', value); }} />
          <Select
            aria-label="处理状态"
            placeholder="处理状态"
            allowClear
            style={{ width: 130 }}
            value={ack || undefined}
            onChange={(value) => setFilter('ack', value)}
            options={[
              { value: 'false', label: '未处理' },
              { value: 'true', label: '已确认' },
            ]}
          />
          <Button icon={<ReloadOutlined />} onClick={load} loading={loading}>刷新</Button>
        </Space>
      </Card>

      {loadError && <Alert type="error" message={loadError} showIcon style={{ marginBottom: 16 }} />}

      <Card className="liquid-glass" style={{ borderRadius: 16, border: 'none' }}>
        <Table
          columns={columns}
          dataSource={data}
          rowKey="id"
          loading={loading}
          scroll={{ x: 'max-content' }}
          size="middle"
          pagination={{
            current: page,
            pageSize,
            total,
            showSizeChanger: true,
            pageSizeOptions: ['10', '20', '50', '100'],
            showTotal: (t) => `共 ${t} 条告警`,
            onChange: (p, ps) => { setPage(p); setPageSize(ps); },
          }}
          locale={{ emptyText: <Text type="secondary">暂无告警数据</Text> }}
        />
      </Card>

      {deliveryAlert && <BackupDeliveries alert={deliveryAlert} onClose={() => setDeliveryAlert(null)} />}

      <Modal
        title={<Space><RobotOutlined style={{ color: '#667eea' }} /><span>AI 根因分析</span></Space>}
        open={analysisVisible}
        onCancel={() => setAnalysisVisible(false)}
        footer={null}
        width={680}
        styles={{ body: { maxHeight: '60vh', overflowY: 'auto' } }}
      >
        {analysisResult ? (
          <div style={{ whiteSpace: 'pre-wrap', lineHeight: 1.8, color: '#d0d0d0', fontSize: 14 }}>
            {analysisResult}
          </div>
        ) : (
          <div style={{ textAlign: 'center', padding: 24, color: '#888' }}>
            <RobotOutlined style={{ fontSize: 32, marginBottom: 12, color: '#667eea' }} />
            <div>正在分析告警根因，请稍候...</div>
          </div>
        )}
      </Modal>
    </div>
  );
}

export default function Alerts() {
  const tenant = useAuthStore((state) => state.tenant?.id);
  return <AlertsWorkspace key={tenant} />;
}
