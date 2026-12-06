import React, { useEffect, useRef, useState } from 'react';
import { Link, useParams, useNavigate } from 'react-router-dom';
import { Alert, Descriptions, Card, Spin, Tabs, Table, Tag, Button, Space, Input, Form, Popconfirm, message, Modal, Select, InputNumber, Typography, Switch } from 'antd';
import { PlusOutlined, CodeOutlined, ReloadOutlined } from '@ant-design/icons';
import ReactECharts from 'echarts-for-react';
import dayjs from 'dayjs';
import client from '../api/client';
import { useAuthStore } from '../store/auth';
import { formatBytes } from '../utils/format';
import WebSSHTerminal from '../components/WebSSHTerminal';
import FileManager from '../components/FileManager';

const { Text } = Typography;

function buildOption(title, data, field, unit) {
  const times = data.map((d) => dayjs(d.timestamp).format('HH:mm:ss'));
  return {
    title: { text: title, left: 'center', textStyle: { fontSize: 14 } },
    tooltip: { trigger: 'axis' },
    grid: { left: 48, right: 24, top: 40, bottom: 40 },
    xAxis: { type: 'category', data: times, axisLabel: { fontSize: 10 } },
    yAxis: { type: 'value', axisLabel: { formatter: `{value}${unit || ''}` } },
    series: [{ name: title, type: 'line', data: data.map((d) => d[field]), smooth: true, showSymbol: false, areaStyle: { opacity: 0.1 } }],
  };
}

function SectionTable({ title, count, unit = '个', empty, dataSource, rowKey, columns }) {
  return (
    <>
      <div style={{ color: '#888', fontSize: 13, marginTop: 8 }}>{title}（共 {count} {unit}）</div>
      {count === 0 ? (
        <Typography.Text type="secondary">{empty}</Typography.Text>
      ) : (
        <Table size="small" dataSource={dataSource} rowKey={rowKey} pagination={false} columns={columns} />
      )}
    </>
  );
}

function LoadFailure({ error, onRetry }) {
  if (!error) return null;
  return <Alert type="error" showIcon message={error} action={<Button size="small" onClick={onRetry}>重试</Button>} />;
}

export default function HostDetail() {
  const { uuid } = useParams();
  const navigate = useNavigate();
  const canCheckBackups = useAuthStore(state => state.user?.role === 'admin');
  const [host, setHost] = useState(null);
  const [metrics, setMetrics] = useState([]);
  const [tags, setTags] = useState([]);
  const [events, setEvents] = useState([]);
  const [assets, setAssets] = useState([]);
  const [channels, setChannels] = useState([]);
  const [channelModal, setChannelModal] = useState(false);
  const [channelForm] = Form.useForm();
  const [loading, setLoading] = useState(true);
  const [loadErrors, setLoadErrors] = useState({});
  const [sectionLoading, setSectionLoading] = useState({});
  const currentUUID = useRef(uuid);
  const [activeKey, setActiveKey] = useState('info');
  const [tagForm] = Form.useForm();
  const [sshOpen, setSshOpen] = useState(false);
  const [vsphereVMs, setVSphereVMs] = useState([]);
  const [vsphereDatastores, setVSphereDatastores] = useState([]);
  const [vsphereNetworks, setVSphereNetworks] = useState([]);
  const [pveNetworks, setPVENetworks] = useState([]);
  const [pveClusterNodes, setPVEClusterNodes] = useState([]);
  const [pveClusterSummary, setPVEClusterSummary] = useState(null);
  const [vsphereLoading, setVSphereLoading] = useState(false);
  const [pveGuests, setPVEGuests] = useState([]);
  const [pveStorages, setPVEStorages] = useState([]);
  const [pveBackups, setPVEBackups] = useState([]);
  const [pveLoading, setPVELoading] = useState(false);
  const [upgradeInfo, setUpgradeInfo] = useState(null);
  const [snapshotModal, setSnapshotModal] = useState(false);
  const [snapshotTarget, setSnapshotTarget] = useState(null); // { type:'pve'|'vsphere', node, vmid, vmtype, vmName }
  const [snapshots, setSnapshots] = useState([]);
  const [guestDetail, setGuestDetail] = useState(null); // { node, vmtype, vmid, config, runtime }
  const [guestDetailOpen, setGuestDetailOpen] = useState(false);
  const [guestDetailLoading, setGuestDetailLoading] = useState(false);
  const [snapshotLoading, setSnapshotLoading] = useState(false);
  const [snapshotName, setSnapshotName] = useState('');

  const clearHostData = () => {
    setHost(null);
    setMetrics([]);
    setTags([]);
    setEvents([]);
    setAssets([]);
    setChannels([]);
    setVSphereVMs([]);
    setVSphereDatastores([]);
    setVSphereNetworks([]);
    setPVENetworks([]);
    setPVEClusterNodes([]);
    setPVEClusterSummary(null);
    setPVEGuests([]);
    setPVEStorages([]);
    setPVEBackups([]);
    setLoadErrors({});
    setSectionLoading({});
  };

  const setLoadError = (section, error) => {
    setLoadErrors((current) => ({
      ...current,
      [section]: error?.response?.data?.error || '加载失败，请刷新重试。',
    }));
  };

  const clearLoadError = (section) => {
    setLoadErrors((current) => {
      if (!current[section]) return current;
      const next = { ...current };
      delete next[section];
      return next;
    });
  };

  const loadHost = async () => {
    const requestUUID = uuid;
    setLoading(true);
    try {
      const resp = await client.get()(`/hosts/${requestUUID}`);
      if (currentUUID.current !== requestUUID) return;
      setHost(resp);
      clearLoadError('host');
    } catch (e) {
      if (currentUUID.current !== requestUUID) return;
      setHost(null);
      setLoadError('host', e);
    } finally {
      if (currentUUID.current === requestUUID) setLoading(false);
    }
  };

  const loadSection = async (section, path, setter, params) => {
    const requestUUID = uuid;
    setSectionLoading((current) => ({ ...current, [section]: true }));
    try {
      const resp = await client.get()(path(requestUUID), params);
      if (currentUUID.current !== requestUUID) return;
      setter(Array.isArray(resp) ? resp : resp.data || []);
      clearLoadError(section);
    } catch (e) {
      if (currentUUID.current === requestUUID) setLoadError(section, e);
    } finally {
      if (currentUUID.current === requestUUID) setSectionLoading((current) => ({ ...current, [section]: false }));
    }
  };

  const loadMetrics = () => loadSection('metrics', (id) => `/hosts/${id}/metrics`, setMetrics, { params: { limit: 120 } });
  const loadTags = () => loadSection('tags', (id) => `/hosts/${id}/tags`, setTags);
  const loadEvents = () => loadSection('events', (id) => `/hosts/${id}/events`, setEvents);
  const loadAssets = () => loadSection('assets', (id) => `/hosts/${id}/assets`, setAssets);
  const loadChannels = () => loadSection('channels', (id) => `/hosts/${id}/channels`, setChannels);

  useEffect(() => {
    currentUUID.current = uuid;
    clearHostData();
    setLoading(true);
    loadHost();
  }, [uuid]);

  // 切换到监控/资产/事件标签时自动加载
  useEffect(() => {
    if (activeKey === 'metrics') loadMetrics();
    if (activeKey === 'assets') loadAssets();
    if (activeKey === 'events') loadEvents();
    if (activeKey === 'channels') loadChannels();
    if (activeKey === 'vsphere') loadVSphere();
    if (activeKey === 'pve') loadPVE();
    // tags 已在初始加载? 这里也刷新
    if (activeKey === 'tags') loadTags();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeKey, uuid]);

  const handleAddTag = async () => {
    try {
      const values = await tagForm.validateFields();
      await client.post()(`/hosts/${uuid}/tags`, values);
      message.success('标签已添加');
      tagForm.resetFields();
      loadTags();
    } catch (e) {
      if (e.errorFields) return;
    }
  };

  const handleDeleteTag = async (id) => {
    try {
      await client.delete()(`/hosts/${uuid}/tags/${id}`);
      message.success('已删除');
      loadTags();
    } catch (e) {}
  };

  const handleCreateChannel = async () => {
    try {
      const values = await channelForm.validateFields();
      await client.post()(`/hosts/${uuid}/channels`, values);
      message.success('渠道已创建，正在自动探测');
      channelForm.resetFields();
      setChannelModal(false);
      loadChannels();
    } catch (e) {
      if (e.errorFields) return;
    }
  };

  const handleProbeChannel = async (id) => {
    try {
      const resp = await client.post()(`/channels/${id}/probe`);
      if (resp.ok) {
        message.success(`探测成功：${resp.os || ''} ${resp.host || ''}`);
      } else {
        message.error(`探测失败：${resp.error || ''} ${resp.detail || ''}`);
      }
      loadChannels();
    } catch (e) {
      message.error('探测请求失败');
    }
  };

  const handleToggleChannel = async (id, enabled) => {
    try {
      await client.put()(`/channels/${id}`, { enabled: !enabled });
      message.success(enabled ? '已禁用' : '已启用');
      loadChannels();
    } catch (e) {}
  };

  const handleDeleteChannel = async (id) => {
    try {
      await client.delete()(`/channels/${id}`);
      message.success('已删除');
      loadChannels();
    } catch (e) {}
  };

  const loadVSphere = async () => {
    const requestUUID = uuid;
    setVSphereLoading(true);
    try {
      const [vmsRes, dsRes, netRes] = await Promise.all([
        client.get()(`/hosts/${requestUUID}/vsphere/vms`),
        client.get()(`/hosts/${requestUUID}/vsphere/datastores`),
        client.get()(`/hosts/${requestUUID}/vsphere/networks`),
      ]);
      if (currentUUID.current !== requestUUID) return;
      setVSphereVMs(vmsRes.vms || []);
      setVSphereDatastores(dsRes.datastores || []);
      setVSphereNetworks(netRes.networks || []);
      clearLoadError('vsphere');
    } catch (e) {
      if (currentUUID.current !== requestUUID) return;
      setVSphereVMs([]);
      setVSphereDatastores([]);
      setVSphereNetworks([]);
      setLoadError('vsphere', e);
      message.error('加载 vSphere 数据失败');
    } finally {
      if (currentUUID.current === requestUUID) setVSphereLoading(false);
    }
  };

  const handleVMPower = async (vmName, action) => {
    try {
      await client.post()(`/hosts/${uuid}/vsphere/vms/${vmName}/power`, { action });
      message.success(`${vmName} ${action} 成功`);
      loadVSphere();
    } catch (e) {
      message.error(e?.response?.data?.error || '操作失败');
    }
  };

  const loadPVE = async () => {
    const requestUUID = uuid;
    setPVELoading(true);
    try {
      const [guestRes, stRes, backupRes, netRes, clusterRes] = await Promise.all([
        client.get()(`/hosts/${requestUUID}/pve/guests`),
        client.get()(`/hosts/${requestUUID}/pve/storage`),
        client.get()(`/hosts/${requestUUID}/pve/backups`),
        client.get()(`/hosts/${requestUUID}/pve/networks`),
        client.get()(`/hosts/${requestUUID}/pve/cluster`),
      ]);
      if (currentUUID.current !== requestUUID) return;
      setPVEGuests(guestRes.guests || []);
      setPVEStorages(stRes.storages || []);
      setPVEBackups(backupRes.jobs || []);
      setPVENetworks(netRes.networks || []);
      const res = clusterRes.resources || [];
      setPVEClusterNodes(res.filter((r) => r.type === 'node'));
      const cluster = res.find((r) => r.type === 'cluster');
      setPVEClusterSummary(cluster || null);
      clearLoadError('pve');
    } catch (e) {
      if (currentUUID.current !== requestUUID) return;
      setPVEGuests([]);
      setPVEStorages([]);
      setPVEBackups([]);
      setPVENetworks([]);
      setPVEClusterNodes([]);
      setPVEClusterSummary(null);
      setLoadError('pve', e);
      message.error('加载 Proxmox VE 数据失败');
    } finally {
      if (currentUUID.current === requestUUID) setPVELoading(false);
    }
  };

  const handlePVEPower = async (guest, action) => {
    try {
      await client.post()(`/hosts/${uuid}/pve/guests/power`, {
        node: guest.node,
        vmid: guest.vmid,
        vmtype: guest.guest_type,
        action,
      });
      message.success(`${guest.name || guest.vmid} ${action} 指令已下发`);
      setTimeout(loadPVE, 2000);
    } catch (e) {
      message.error(e?.response?.data?.error || '操作失败');
    }
  };

  // ── 快照管理 ────────────────────────────────────────────────────────────
  const loadSnapshots = async (target) => {
    setSnapshotLoading(true);
    try {
      let resp;
      if (target.type === 'pve') {
        resp = await client.get()(`/hosts/${uuid}/pve/snapshots`, {
          node: target.node, vmtype: target.vmtype, vmid: target.vmid,
        });
        setSnapshots(resp.snapshots || []);
      } else {
        resp = await client.get()(`/hosts/${uuid}/vsphere/vms/${target.vmName}/snapshots`);
        setSnapshots(resp.snapshots || []);
      }
    } catch (e) {
      setSnapshots([]);
      message.error('加载快照失败');
    } finally {
      setSnapshotLoading(false);
    }
  };

  const openSnapshots = (target) => {
    setSnapshotTarget(target);
    setSnapshotName('');
    setSnapshots([]);
    setSnapshotModal(true);
    loadSnapshots(target);
  };

  const handleCreateSnapshot = async () => {
    if (!snapshotName.trim()) { message.error('请输入快照名称'); return; }
    try {
      if (snapshotTarget.type === 'pve') {
        await client.post()(`/hosts/${uuid}/pve/snapshots`, {
          node: snapshotTarget.node, vmtype: snapshotTarget.vmtype,
          vmid: snapshotTarget.vmid, name: snapshotName.trim(),
        });
      } else {
        await client.post()(`/hosts/${uuid}/vsphere/vms/${snapshotTarget.vmName}/snapshots`, {
          name: snapshotName.trim(),
        });
      }
      message.success('快照已创建');
      setSnapshotName('');
      loadSnapshots(snapshotTarget);
      if (snapshotTarget.type === 'pve') loadPVE(); else loadVSphere();
    } catch (e) {
      message.error(e?.response?.data?.error || '创建失败');
    }
  };

  const handleSnapshotAction = async (snapName, action) => {
    try {
      if (snapshotTarget.type === 'pve') {
        if (action === 'delete') {
          await client.delete()(`/hosts/${uuid}/pve/snapshots`, {
            node: snapshotTarget.node, vmtype: snapshotTarget.vmtype,
            vmid: snapshotTarget.vmid, snap_name: snapName,
          });
        } else {
          await client.post()(`/hosts/${uuid}/pve/snapshots/rollback`, {
            node: snapshotTarget.node, vmtype: snapshotTarget.vmtype,
            vmid: snapshotTarget.vmid, snap_name: snapName,
          });
        }
      } else if (action === 'delete') {
        await client.delete()(`/hosts/${uuid}/vsphere/vms/${snapshotTarget.vmName}/snapshots`, { snap_name: snapName });
      } else {
        await client.post()(`/hosts/${uuid}/vsphere/vms/${snapshotTarget.vmName}/snapshots/rollback`, { snap_name: snapName });
      }
      message.success(action === 'delete' ? '快照已删除' : '已回滚');
      loadSnapshots(snapshotTarget);
    } catch (e) {
      message.error(e?.response?.data?.error || '操作失败');
    }
  };

  const openGuestDetail = async (guest) => {
    setGuestDetailOpen(true);
    setGuestDetailLoading(true);
    setGuestDetail({ node: guest.node, vmtype: guest.guest_type, vmid: guest.vmid });
    try {
      const resp = await client.get()(`/hosts/${uuid}/pve/guest`, {
        node: guest.node, vmtype: guest.guest_type, vmid: guest.vmid,
      });
      setGuestDetail(resp);
    } catch (e) {
      message.error('加载详情失败');
    } finally {
      setGuestDetailLoading(false);
    }
  };

  const checkUpgrade = async () => {
    try {
      const resp = await client.post()(`/agents/upgrade/${uuid}`);
      setUpgradeInfo(resp);
      if (resp.available) {
        message.info(`新版本 ${resp.latest} 可用，点击下方按钮触发升级`);
      } else {
        message.success('已是最新版本');
      }
    } catch (e) {
      message.error('检查升级失败');
    }
  };

  const handleUpgrade = async () => {
    try {
      await client.post()(`/hosts/${uuid}/agent/upgrade`);
      message.success('升级指令已下发，Agent 将自动拉取并重启');
    } catch (e) {
      message.error(e?.response?.data?.error || '升级失败');
    }
  };

  if (loading) return <Spin size="large" tip="正在加载主机信息…" style={{ display: 'block', margin: '100px auto' }} />;
  if (!host) return <div style={{ maxWidth: 560, margin: '80px auto' }}>
    <Alert type={loadErrors.host ? 'error' : 'warning'} showIcon message={loadErrors.host || '未找到这台主机'}
      action={<Space><Button size="small" onClick={loadHost}>重试</Button><Button size="small" onClick={() => navigate('/hosts')}>返回主机列表</Button></Space>} />
  </div>;

  const latestAsset = assets[0];
  let hostDetail = null;
  if (latestAsset) {
    try { hostDetail = JSON.parse(latestAsset.payload); } catch (e) {}
  }
  const gpus = hostDetail?.gpus || [];

  const tagColumns = [
    { title: '键', dataIndex: 'key', key: 'key' },
    { title: '值', dataIndex: 'value', key: 'value' },
    {
      title: '操作', key: 'action',
      render: (_, r) => (
        <Popconfirm title="确认删除标签？" onConfirm={() => handleDeleteTag(r.id)}>
          <Button type="link" danger>删除</Button>
        </Popconfirm>
      ),
    },
  ];

  const eventColumns = [
    { title: 'ID', dataIndex: 'id', key: 'id', width: 80 },
    { title: '类型', dataIndex: 'type', key: 'type', render: (v) => <Tag>{v}</Tag> },
    { title: '级别', dataIndex: 'level', key: 'level', render: (v) => <Tag color={v === 'critical' ? 'red' : v === 'warning' ? 'orange' : 'blue'}>{v}</Tag> },
    { title: '消息', dataIndex: 'message', key: 'message', ellipsis: true },
    { title: '时间', dataIndex: 'created_at', key: 'created_at', render: (t) => dayjs(t).format('YYYY-MM-DD HH:mm:ss') },
  ];

  const items = [
    {
      key: 'info',
      label: '基本信息',
      children: (
        <Descriptions bordered column={{ xs: 1, sm: 2 }}>
          <Descriptions.Item label="主机名">{host.hostname}</Descriptions.Item>
          <Descriptions.Item label="UUID">{host.uuid}</Descriptions.Item>
          <Descriptions.Item label="操作系统">{host.os} {host.os_version}</Descriptions.Item>
          <Descriptions.Item label="架构">{host.arch}</Descriptions.Item>
          <Descriptions.Item label="IP">{host.ip}</Descriptions.Item>
          <Descriptions.Item label="公网IP">{host.public_ip || '-'}</Descriptions.Item>
          <Descriptions.Item label="CPU">{host.cpu_model} ({host.cpu_cores}核)</Descriptions.Item>
          <Descriptions.Item label="内存">{formatBytes(host.memory_total)}</Descriptions.Item>
          <Descriptions.Item label="磁盘">{formatBytes(host.disk_total)}</Descriptions.Item>
          <Descriptions.Item label="GPU">
            {gpus.length > 0 ? gpus.map((g) => `${g.name}（${formatBytes(g.memory_total)}）`).join('、') : '无'}
          </Descriptions.Item>
          <Descriptions.Item label="Agent版本">
            <Space>
              <span>{host.agent_version || '-'}</span>
              <Button
                type="link"
                size="small"
                icon={<ReloadOutlined />}
                style={{ padding: 0, fontSize: 12 }}
                onClick={checkUpgrade}
                title="检查升级"
              />
            </Space>
          </Descriptions.Item>
          <Descriptions.Item label="状态">
            <Tag color={host.status === 'online' ? 'green' : 'red'}>{host.status === 'online' ? '在线' : '离线'}</Tag>
          </Descriptions.Item>
          <Descriptions.Item label="最后心跳">{host.last_heartbeat ? dayjs(host.last_heartbeat).format('YYYY-MM-DD HH:mm:ss') : '-'}</Descriptions.Item>
        </Descriptions>
      ),
    },
    {
      key: 'metrics',
      label: '监控',
      children: <Spin spinning={sectionLoading.metrics}>
        <Space direction="vertical" style={{ width: '100%' }} size={16}>
          <Button onClick={loadMetrics}>{metrics.length ? '刷新' : '加载监控数据'}</Button>
          <LoadFailure error={loadErrors.metrics} onRetry={loadMetrics} />
          {metrics.length === 0 ? <Typography.Text type="secondary">暂无监控数据</Typography.Text> : <>
            <ReactECharts option={buildOption('CPU 使用率', metrics, 'cpu_percent', '%')} style={{ height: 280 }} />
            <ReactECharts option={buildOption('内存使用率', metrics, 'mem_percent', '%')} style={{ height: 280 }} />
            <ReactECharts option={buildOption('系统负载', metrics, 'load1', '')} style={{ height: 280 }} />
          </>}
        </Space>
      </Spin>,
    },
    {
      key: 'tags',
      label: '标签',
      children: (
        <Space direction="vertical" style={{ width: '100%' }} size={16}>
          <Form form={tagForm} layout="inline" onFinish={handleAddTag}>
            <Form.Item name="key" rules={[{ required: true, message: '键必填' }]}>
              <Input placeholder="键" />
            </Form.Item>
            <Form.Item name="value">
              <Input placeholder="值" />
            </Form.Item>
            <Form.Item>
              <Button type="primary" htmlType="submit" icon={<PlusOutlined />}>添加</Button>
            </Form.Item>
            <Form.Item>
              <Button onClick={loadTags}>刷新</Button>
            </Form.Item>
          </Form>
          <LoadFailure error={loadErrors.tags} onRetry={loadTags} />
          <Spin spinning={sectionLoading.tags}>
            {tags.length ? <Table columns={tagColumns} dataSource={tags} rowKey="id" size="small" pagination={false} /> : <Typography.Text type="secondary">暂无标签</Typography.Text>}
          </Spin>
        </Space>
      ),
    },
    {
      key: 'assets',
      label: '资产明细',
      children: (() => {
        const latest = assets[0];
        let detail = null;
        if (latest) {
          try { detail = JSON.parse(latest.payload); } catch (e) {}
        }
        const diskCols = [
          { title: '设备', dataIndex: 'device', key: 'device' },
          { title: '挂载点', dataIndex: 'mountpoint', key: 'mountpoint' },
          { title: '类型', dataIndex: 'fstype', key: 'fstype' },
          { title: '总量', dataIndex: 'total', key: 'total', render: formatBytes },
          { title: '已用', dataIndex: 'used', key: 'used', render: formatBytes },
          { title: '使用率', dataIndex: 'used_percent', key: 'used_percent', render: (v) => `${v?.toFixed(1)}%` },
        ];
        const netCols = [
          { title: '网卡', dataIndex: 'name', key: 'name' },
          { title: 'IP', dataIndex: 'ip', key: 'ip' },
          { title: 'MAC', dataIndex: 'mac', key: 'mac' },
          { title: '入站', dataIndex: 'bytes_recv', key: 'bytes_recv', render: formatBytes },
          { title: '出站', dataIndex: 'bytes_sent', key: 'bytes_sent', render: formatBytes },
        ];
        const procCols = [
          { title: 'PID', dataIndex: 'pid', key: 'pid' },
          { title: '名称', dataIndex: 'name', key: 'name' },
          { title: '用户', dataIndex: 'username', key: 'username' },
          { title: 'CPU%', dataIndex: 'cpu_percent', key: 'cpu_percent', render: (v) => v?.toFixed(1) },
          { title: '内存%', dataIndex: 'mem_percent', key: 'mem_percent', render: (v) => v?.toFixed(1) },
        ];
        const gpuCols = [
          { title: '型号', dataIndex: 'name', key: 'name' },
          { title: '厂商', dataIndex: 'vendor', key: 'vendor' },
          { title: '显存', dataIndex: 'memory_total', key: 'memory_total', render: formatBytes },
          { title: '显存已用', dataIndex: 'memory_used', key: 'memory_used', render: formatBytes },
          { title: '驱动', dataIndex: 'driver_version', key: 'driver_version' },
          { title: '温度', dataIndex: 'temperature_c', key: 'temperature_c', render: (v) => (v || v === 0 ? `${v}°C` : '-') },
          { title: '利用率', dataIndex: 'utilization_gpu', key: 'utilization_gpu', render: (v) => (v || v === 0 ? `${v}%` : '-') },
        ];
        const tempCols = [
          { title: '传感器', dataIndex: 'sensor_key', key: 'sensor_key' },
          { title: '温度', dataIndex: 'temp', key: 'temp', render: (v) => `${v}°C` },
          { title: '高温阈值', dataIndex: 'high', key: 'high', render: (v) => (v ? `${v}°C` : '-') },
          { title: '临界阈值', dataIndex: 'critical', key: 'critical', render: (v) => (v ? `${v}°C` : '-') },
        ];
        return (
          <Space direction="vertical" style={{ width: '100%' }} size={16}>
            <Button onClick={loadAssets}>刷新资产快照</Button>
            <LoadFailure error={loadErrors.assets} onRetry={loadAssets} />
            <Spin spinning={sectionLoading.assets}>{assets.length === 0 ? (
              <span>暂无资产快照</span>
            ) : (
              <>
                <div style={{ color: '#888' }}>最近快照：{dayjs(latest.created_at).format('YYYY-MM-DD HH:mm:ss')}</div>
                {detail?.disk_partitions && (
                  <Table title="磁盘分区" columns={diskCols} dataSource={detail.disk_partitions} rowKey="mountpoint" size="small" pagination={false} />
                )}
                {detail?.gpus && detail.gpus.length > 0 && (
                  <Table title="GPU" columns={gpuCols} dataSource={detail.gpus} rowKey="uuid" size="small" pagination={false} />
                )}
                {detail?.temperatures && detail.temperatures.length > 0 && (
                  <Table title="温度传感器" columns={tempCols} dataSource={detail.temperatures} rowKey="sensor_key" size="small" pagination={false} />
                )}
                {detail?.network_interfaces && (
                  <Table title="网络接口" columns={netCols} dataSource={detail.network_interfaces} rowKey="name" size="small" pagination={false} />
                )}
                {detail?.processes && (
                  <Table title="进程（前 50）" columns={procCols} dataSource={detail.processes} rowKey="pid" size="small" pagination={{ pageSize: 10 }} />
                )}
              </>
            )}</Spin>
          </Space>
        );
      })(),
    },
    {
      key: 'channels',
      label: '采集渠道',
      children: (
        <Space direction="vertical" style={{ width: '100%' }} size={16}>
          <Space>
            <Button type="primary" icon={<PlusOutlined />} onClick={() => setChannelModal(true)}>添加渠道</Button>
            <Button onClick={loadChannels}>刷新</Button>
          </Space>
          <LoadFailure error={loadErrors.channels} onRetry={loadChannels} />
          <Spin spinning={sectionLoading.channels}>{channels.length === 0 ? (
              <Typography.Text type="secondary">
                暂无采集渠道。当主机无法安装 Agent 时，可配置 SSH / Windows Admin Center / 宝塔面板 / Prometheus / SNMP / WinRM / vSphere / Proxmox VE 渠道远程采集指标。
              </Typography.Text>
          ) : (
            <Table
              size="small"
              rowKey="id"
              dataSource={channels}
              pagination={false}
              columns={[
                { title: '类型', dataIndex: 'type', key: 'type', width: 130, render: (v) => <Tag color={v === 'ssh' ? 'blue' : v === 'wac' ? 'purple' : v === 'baota' ? 'green' : v === 'prometheus' ? 'cyan' : v === 'snmp' ? 'orange' : v === 'vsphere' ? 'pink' : v === 'pve' ? 'orange' : v === '1panel' ? 'green' : 'magenta'}>{v}</Tag> },
                { title: '地址', dataIndex: 'address', key: 'address' },
                { title: '接入方式', dataIndex: 'auth_mode', key: 'auth_mode', width: 120 },
                { title: '优先级', dataIndex: 'priority', key: 'priority', width: 80 },
                {
                  title: '状态', dataIndex: 'last_status', key: 'last_status', width: 110,
                  render: (v) => {
                    const map = { ok: ['green', '正常'], unreachable: ['red', '不可达'], auth_failed: ['orange', '认证失败'], denied: ['volcano', '权限不足'], unsupported: ['default', '不兼容'], parse_error: ['gold', '解析错误'] };
                    const m = map[v] || ['default', v || '未探测'];
                    return <Tag color={m[0]}>{m[1]}</Tag>;
                  },
                },
                { title: '最近探测', dataIndex: 'last_probe_at', key: 'last_probe_at', width: 170, render: (t) => t ? dayjs(t).format('MM-DD HH:mm:ss') : '-' },
                { title: '失败次数', dataIndex: 'fail_count', key: 'fail_count', width: 90 },
                { title: '启用', dataIndex: 'enabled', key: 'enabled', width: 70, render: (v, r) => <Switch checked={v} size="small" onChange={() => handleToggleChannel(r.id, v)} /> },
                {
                  title: '操作', key: 'action', width: 140,
                  render: (_, r) => (
                    <Space size={0}>
                      <Button type="link" size="small" onClick={() => handleProbeChannel(r.id)}>探测</Button>
                      <Popconfirm title="确认删除该渠道？" onConfirm={() => handleDeleteChannel(r.id)}>
                        <Button type="link" danger size="small">删除</Button>
                      </Popconfirm>
                    </Space>
                  ),
                },
              ]}
            />
          )}</Spin>
        </Space>
      ),
    },
    {
      key: 'events',
      label: '事件',
      children: (
        <Space direction="vertical" style={{ width: '100%' }} size={16}>
          <Button onClick={loadEvents}>加载事件</Button>
          <LoadFailure error={loadErrors.events} onRetry={loadEvents} />
          <Spin spinning={sectionLoading.events}>
            {events.length ? <Table columns={eventColumns} dataSource={events} rowKey="id" size="small" pagination={{ pageSize: 20 }} /> : <Typography.Text type="secondary">暂无事件</Typography.Text>}
          </Spin>
        </Space>
      ),
    },
    {
      key: 'files',
      label: '文件',
      children: <FileManager host={host} />,
    },
    {
      key: 'assets-inventory',
      label: '资产清单',
      children: (
        <div style={{ padding: '8px 0' }}>
          <Text>进程、监听端口和已安装软件包清单，由 Agent 每 5 分钟自动采集。</Text>
          <br />
          <Button type="primary" href={`/hosts/${uuid}/assets`} target="_self">
            进入资产清单 →
          </Button>
        </div>
      ),
    },
    {
      key: 'vsphere',
      label: 'vSphere',
      children: (
        <Spin spinning={vsphereLoading}>
          <Space direction="vertical" style={{ width: '100%' }} size={16}>
            <Space><Button onClick={loadVSphere}>刷新</Button>{canCheckBackups && <Link to={{ pathname: '/backup-probes', search: new URLSearchParams({ target: `vsphere/${uuid}` }).toString() }}>检查备份</Link>}</Space>
            <LoadFailure error={loadErrors.vsphere} onRetry={loadVSphere} />
            <SectionTable
              title="虚拟机" unit="台" count={vsphereVMs.length} empty="暂无虚拟机数据"
              dataSource={vsphereVMs} rowKey="name"
              columns={[
                { title: '名称', dataIndex: 'name', key: 'name' },
                {
                  title: '状态', dataIndex: 'power_state', key: 'power_state', width: 100,
                  render: (v) => {
                    const map = { poweredOn: ['green', '已开机'], poweredOff: ['default', '已关机'], suspended: ['orange', '已挂起'] };
                    const m = map[v] || ['cyan', v || '-'];
                    return <Tag color={m[0]}>{m[1]}</Tag>;
                  },
                },
                { title: 'CPU', dataIndex: 'num_cpu', key: 'num_cpu', width: 70 },
                { title: '内存', dataIndex: 'memory_mb', key: 'memory_mb', width: 100, render: (v) => v ? `${(v / 1024).toFixed(1)} GB` : '-' },
                { title: 'IP', dataIndex: 'ip_address', key: 'ip_address', width: 140 },
                { title: 'Guest OS', dataIndex: 'guest_os', key: 'guest_os' },
                { title: '快照数', dataIndex: 'snapshot_count', key: 'snapshot_count', width: 80 },
                {
                  title: '操作', key: 'action', width: 320,
                  render: (_, r) => (
                    <Space size={4}>
                      {r.power_state !== 'poweredOn' && <Button type="link" size="small" onClick={() => handleVMPower(r.name, 'on')}>开机</Button>}
                      {r.power_state === 'poweredOn' && (
                        <>
                          <Button type="link" size="small" onClick={() => handleVMPower(r.name, 'off')}>关机</Button>
                          <Button type="link" size="small" onClick={() => handleVMPower(r.name, 'reset')}>重启</Button>
                          <Button type="link" size="small" onClick={() => handleVMPower(r.name, 'suspend')}>挂起</Button>
                        </>
                      )}
                      <Button type="link" size="small" onClick={() => openSnapshots({ type: 'vsphere', vmName: r.name })}>快照</Button>
                    </Space>
                  ),
                },
              ]}
            />
            <SectionTable
              title="数据存储" count={vsphereDatastores.length} empty="暂无数据存储数据"
              dataSource={vsphereDatastores} rowKey="name"
              columns={[
                { title: '名称', dataIndex: 'name', key: 'name' },
                { title: '类型', dataIndex: 'type', key: 'type', width: 100 },
                { title: '容量', dataIndex: 'capacity', key: 'capacity', width: 120, render: formatBytes },
                { title: '可用空间', dataIndex: 'free_space', key: 'free_space', width: 120, render: formatBytes },
                {
                  title: '使用率', dataIndex: 'capacity', key: 'used_pct', width: 100,
                  render: (v, r) => (!v || v === 0) ? '-' : `${((v - r.free_space) / v * 100).toFixed(1)}%`,
                },
                { title: '可访问', dataIndex: 'accessible', key: 'accessible', width: 80, render: (v) => v ? <Tag color="green">是</Tag> : <Tag color="red">否</Tag> },
              ]}
            />
            <SectionTable
              title="网络" count={vsphereNetworks.length} empty="暂无网络数据"
              dataSource={vsphereNetworks} rowKey="name"
              columns={[
                { title: '名称', dataIndex: 'name', key: 'name' },
                { title: '类型', dataIndex: 'type', key: 'type', width: 160, render: (v) => <Tag color="geekblue">{v}</Tag> },
                { title: '摘要', dataIndex: 'summary', key: 'summary', ellipsis: true },
              ]}
            />
          </Space>
        </Spin>
      ),
    },
    {
      key: 'pve',
      label: 'Proxmox VE',
      children: (
        <Spin spinning={pveLoading}>
          <Space direction="vertical" style={{ width: '100%' }} size={16}>
            <Space><Button onClick={loadPVE}>刷新</Button>{canCheckBackups && <Link to={{ pathname: '/backup-probes', search: new URLSearchParams({ target: `pve/${uuid}` }).toString() }}>检查备份</Link>}</Space>
            <LoadFailure error={loadErrors.pve} onRetry={loadPVE} />
            {pveClusterSummary && (
              <Space wrap size={24} style={{ padding: '8px 4px' }}>
                <Text>集群：<strong>{pveClusterSummary.name || '-'}</strong></Text>
                <Text type="secondary">CPU：{pveClusterSummary.cpu != null ? (pveClusterSummary.cpu * 100).toFixed(1) : '-'}% / {pveClusterSummary.maxcpu || '-'} 核</Text>
                <Text type="secondary">内存：{pveClusterSummary.maxmem ? `${((pveClusterSummary.mem / pveClusterSummary.maxmem) * 100).toFixed(1)}%` : '-'}</Text>
                <Text type="secondary">磁盘：{pveClusterSummary.maxdisk ? `${((pveClusterSummary.disk / pveClusterSummary.maxdisk) * 100).toFixed(1)}%` : '-'}</Text>
              </Space>
            )}
            <SectionTable
              title="集群节点" count={pveClusterNodes.length} empty="暂无集群节点"
              dataSource={pveClusterNodes} rowKey="id"
              columns={[
                { title: '节点', dataIndex: 'name', key: 'name' },
                { title: '状态', dataIndex: 'status', key: 'status', width: 90, render: (v) => <Tag color={v === 'online' ? 'green' : 'red'}>{v === 'online' ? '在线' : v}</Tag> },
                { title: 'CPU', key: 'cpu', width: 120, render: (_, r) => r.maxcpu ? `${((r.cpu * 100)).toFixed(1)}% / ${r.maxcpu}核` : '-' },
                { title: '内存', key: 'mem', width: 140, render: (_, r) => r.maxmem ? `${((r.mem / r.maxmem) * 100).toFixed(1)}%` : '-' },
                { title: '磁盘', key: 'disk', width: 140, render: (_, r) => r.maxdisk ? `${((r.disk / r.maxdisk) * 100).toFixed(1)}%` : '-' },
                { title: '运行时长', dataIndex: 'uptime', key: 'uptime', width: 120, render: (v) => v ? `${Math.floor(v / 86400)}天${Math.floor((v % 86400) / 3600)}时` : '-' },
              ]}
            />
            <SectionTable
              title="虚拟机 / 容器" count={pveGuests.length} empty="暂无虚拟机/容器数据"
              dataSource={pveGuests} rowKey={(r) => `${r.node}-${r.guest_type}-${r.vmid}`}
              columns={[
                { title: 'ID', dataIndex: 'vmid', key: 'vmid', width: 70 },
                { title: '名称', dataIndex: 'name', key: 'name' },
                { title: '类型', dataIndex: 'guest_type', key: 'guest_type', width: 90, render: (v) => <Tag color={v === 'qemu' ? 'geekblue' : 'purple'}>{v === 'qemu' ? 'VM' : 'LXC'}</Tag> },
                { title: '节点', dataIndex: 'node', key: 'node', width: 110 },
                {
                  title: '状态', dataIndex: 'status', key: 'status', width: 90,
                  render: (v) => {
                    const map = { running: ['green', '运行中'], stopped: ['default', '已停止'], paused: ['orange', '已暂停'] };
                    const m = map[v] || ['cyan', v || '-'];
                    return <Tag color={m[0]}>{m[1]}</Tag>;
                  },
                },
                { title: 'CPU', dataIndex: 'cpus', key: 'cpus', width: 70, render: (v) => v ? `${v}核` : '-' },
                { title: '内存', dataIndex: 'maxmem', key: 'maxmem', width: 100, render: formatBytes },
                { title: '磁盘', dataIndex: 'maxdisk', key: 'maxdisk', width: 100, render: formatBytes },
                {
                  title: '操作', key: 'action', width: 320,
                  render: (_, r) => (
                    <Space size={4}>
                      {r.status !== 'running' && <Button type="link" size="small" onClick={() => handlePVEPower(r, 'start')}>开机</Button>}
                      {r.status === 'running' && (
                        <>
                          <Button type="link" size="small" onClick={() => handlePVEPower(r, 'stop')}>关机</Button>
                          <Button type="link" size="small" onClick={() => handlePVEPower(r, 'reboot')}>重启</Button>
                          {r.guest_type === 'qemu' && <Button type="link" size="small" onClick={() => handlePVEPower(r, 'suspend')}>挂起</Button>}
                        </>
                      )}
                      <Button type="link" size="small" onClick={() => openSnapshots({ type: 'pve', node: r.node, vmid: r.vmid, vmtype: r.guest_type })}>快照</Button>
                      <Button type="link" size="small" onClick={() => openGuestDetail(r)}>详情</Button>
                    </Space>
                  ),
                },
              ]}
            />
            <SectionTable
              title="数据存储" count={pveStorages.length} empty="暂无数据存储数据"
              dataSource={pveStorages} rowKey={(r) => `${r.node}-${r.storage}`}
              columns={[
                { title: '名称', dataIndex: 'storage', key: 'storage' },
                { title: '节点', dataIndex: 'node', key: 'node', width: 110 },
                { title: '类型', dataIndex: 'type', key: 'type', width: 100 },
                { title: '容量', dataIndex: 'total', key: 'total', width: 110, render: formatBytes },
                { title: '已用', dataIndex: 'used', key: 'used', width: 110, render: formatBytes },
                {
                  title: '使用率', dataIndex: 'total', key: 'used_pct', width: 100,
                  render: (v, r) => (!v || v === 0) ? '-' : `${(r.used / v * 100).toFixed(1)}%`,
                },
                { title: '状态', dataIndex: 'active', key: 'active', width: 80, render: (v) => v === 1 ? <Tag color="green">激活</Tag> : <Tag color="red">未激活</Tag> },
              ]}
            />
            <SectionTable
              title="备份任务" count={pveBackups.length} empty="暂无备份任务"
              dataSource={pveBackups} rowKey="id"
              columns={[
                { title: '任务', dataIndex: 'id', key: 'id', render: (v, r) => `${v}${r.comment ? `（${r.comment}）` : ''}` },
                { title: '节点', dataIndex: 'node', key: 'node', width: 110 },
                { title: '存储', dataIndex: 'storage', key: 'storage', width: 110 },
                { title: 'VMID', dataIndex: 'vmid', key: 'vmid', width: 120, ellipsis: true },
                { title: '模式', dataIndex: 'mode', key: 'mode', width: 90 },
                { title: '启用', dataIndex: 'enabled', key: 'enabled', width: 70, render: (v) => v === 1 ? <Tag color="green">是</Tag> : <Tag color="default">否</Tag> },
                {
                  title: '最近状态', dataIndex: 'status', key: 'status', width: 100,
                  render: (v) => v === 'OK' ? <Tag color="green">成功</Tag> : v === 'ERROR' ? <Tag color="red">失败</Tag> : <Tag>未运行</Tag>,
                },
                { title: '耗时', dataIndex: 'duration', key: 'duration', width: 80, render: (v) => v ? `${Math.round(v)}s` : '-' },
                { title: '最近运行', dataIndex: 'starttime', key: 'starttime', width: 160, render: (v) => v ? dayjs(v * 1000).format('YYYY-MM-DD HH:mm:ss') : '-' },
              ]}
            />
            <SectionTable
              title="网络" count={pveNetworks.length} empty="暂无网络配置"
              dataSource={pveNetworks} rowKey={(r) => `${r.node}-${r.iface}`}
              columns={[
                { title: '接口', dataIndex: 'iface', key: 'iface' },
                { title: '节点', dataIndex: 'node', key: 'node', width: 110 },
                { title: '类型', dataIndex: 'type', key: 'type', width: 100, render: (v) => <Tag color={v === 'bridge' ? 'blue' : v === 'bond' ? 'purple' : 'default'}>{v}</Tag> },
                { title: '地址', dataIndex: 'cidr', key: 'cidr', width: 160, render: (v) => v || '-' },
                { title: '网关', dataIndex: 'gateway', key: 'gateway', width: 140, render: (v) => v || '-' },
                { title: '桥接端口', dataIndex: 'bridge_ports', key: 'bridge_ports', width: 140, render: (v) => v || '-' },
                { title: '方式', dataIndex: 'method', key: 'method', width: 90 },
                { title: '状态', dataIndex: 'active', key: 'active', width: 80, render: (v) => v === 1 ? <Tag color="green">启用</Tag> : <Tag color="default">停用</Tag> },
              ]}
            />
          </Space>
        </Spin>
      ),
    },
  ];

  return (
    <div>
      <div className="page-header" style={{ marginBottom: 16 }}>
        <Space>
          <Button type="link" style={{ padding: 0, fontSize: 13, color: 'rgba(0,0,0,0.45)' }} onClick={() => navigate(-1)}>← 返回</Button>
          <div className="page-title">{host.hostname}</div>
          <Tag color={host.status === 'online' ? 'green' : 'red'} style={{ borderRadius: 20, padding: '2px 12px', fontWeight: 600 }}>
            {host.status === 'online' ? '在线' : '离线'}
          </Tag>
        </Space>
        <Text type="secondary" style={{ fontSize: 12 }}>UUID: {host.uuid} &nbsp;|&nbsp; {host.ip}</Text>
        <Button
          type="primary"
          icon={<CodeOutlined />}
          style={{ marginTop: 12, borderRadius: 8 }}
          onClick={() => setSshOpen(true)}
        >
          打开终端
        </Button>
      </div>
      <Card className="liquid-glass" style={{ borderRadius: 16, border: 'none' }} styles={{ body: { padding: 16 } }}>
        <Tabs
          activeKey={activeKey}
          onChange={setActiveKey}
          items={items}
          size="large"
          style={{ marginTop: -8 }}
        />
      </Card>

      <WebSSHTerminal open={sshOpen} host={host} onClose={() => setSshOpen(false)} />

      <Modal
        title="快照管理"
        open={snapshotModal}
        onCancel={() => setSnapshotModal(false)}
        footer={null}
        width={560}
      >
        <Space direction="vertical" style={{ width: '100%' }} size={12}>
          <Space.Compact style={{ width: '100%' }}>
            <Input
              placeholder="新快照名称"
              value={snapshotName}
              onChange={(e) => setSnapshotName(e.target.value)}
              onPressEnter={handleCreateSnapshot}
            />
            <Button type="primary" onClick={handleCreateSnapshot}>创建快照</Button>
          </Space.Compact>

          <Spin spinning={snapshotLoading}>
            {snapshots.length === 0 ? (
              <Text type="secondary">暂无快照</Text>
            ) : (
              <Table
                size="small"
                dataSource={snapshots}
                rowKey="name"
                pagination={false}
                columns={[
                  {
                    title: '名称', dataIndex: 'name', key: 'name',
                    render: (v, r) => <Space>{v}{(r.current === true || r.parent === 'current') && <Tag color="green">当前</Tag>}</Space>,
                  },
                  { title: '描述', dataIndex: 'description', key: 'description', ellipsis: true },
                  {
                    title: '创建时间', dataIndex: 'create_time', key: 'create_time', width: 160,
                    render: (v, r) => r.snaptime ? dayjs(r.snaptime * 1000).format('YYYY-MM-DD HH:mm:ss') : (v || '-'),
                  },
                  {
                    title: '操作', key: 'action', width: 150,
                    render: (_, r) => (
                      <Space size={4}>
                        {!r.current && (
                          <Popconfirm title="回滚到此快照？" onConfirm={() => handleSnapshotAction(r.name, 'rollback')}>
                            <Button type="link" size="small">回滚</Button>
                          </Popconfirm>
                        )}
                        <Popconfirm title="确认删除该快照？" onConfirm={() => handleSnapshotAction(r.name, 'delete')}>
                          <Button type="link" danger size="small">删除</Button>
                        </Popconfirm>
                      </Space>
                    ),
                  },
                ]}
              />
            )}
          </Spin>
        </Space>
      </Modal>

      <Modal
        title={`${guestDetail?.vmtype === 'lxc' ? 'LXC 容器' : '虚拟机'}详情`}
        open={guestDetailOpen}
        onCancel={() => setGuestDetailOpen(false)}
        footer={null}
        width={620}
      >
        <Spin spinning={guestDetailLoading}>
          {guestDetail ? (
            <Space direction="vertical" style={{ width: '100%' }} size={12}>
              {guestDetail.runtime && (
                <Space wrap size={16}>
                  <Text>状态：<Tag color={guestDetail.runtime.status === 'running' ? 'green' : 'default'}>{guestDetail.runtime.status === 'running' ? '运行中' : guestDetail.runtime.status || '-'}</Tag></Text>
                  <Text>CPU：{guestDetail.runtime.cpu != null ? (guestDetail.runtime.cpu * 100).toFixed(1) + '%' : '-'}</Text>
                  <Text>内存：{guestDetail.runtime.mem != null ? `${formatBytes(guestDetail.runtime.mem)} / ${formatBytes(guestDetail.runtime.maxmem)}` : '-'}</Text>
                </Space>
              )}
              {guestDetail.runtime && (
                <Space wrap size={16}>
                  <Text type="secondary">磁盘：{guestDetail.runtime.disk != null ? `${formatBytes(guestDetail.runtime.disk)} / ${formatBytes(guestDetail.runtime.maxdisk)}` : '-'}</Text>
                  <Text type="secondary">入站：{formatBytes(guestDetail.runtime.netin)}</Text>
                  <Text type="secondary">出站：{formatBytes(guestDetail.runtime.netout)}</Text>
                  <Text type="secondary">运行时长：{guestDetail.runtime.uptime ? `${Math.floor(guestDetail.runtime.uptime / 86400)}天${Math.floor((guestDetail.runtime.uptime % 86400) / 3600)}时` : '-'}</Text>
                </Space>
              )}
              <Table
                size="small"
                dataSource={Object.entries(guestDetail.config || {}).map(([key, value]) => ({ key, value: String(value ?? '') }))}
                rowKey="key"
                pagination={false}
                columns={[
                  { title: '配置项', dataIndex: 'key', key: 'key', width: 200 },
                  { title: '值', dataIndex: 'value', key: 'value', ellipsis: true },
                ]}
              />
            </Space>
          ) : (
            <Text type="secondary">暂无详情</Text>
          )}
        </Spin>
      </Modal>

      <Modal
        title="添加采集渠道"
        open={channelModal}
        onOk={handleCreateChannel}
        onCancel={() => { setChannelModal(false); channelForm.resetFields(); }}
        okText="创建并探测"
        cancelText="取消"
        width={520}
      >
        <Form form={channelForm} layout="vertical" initialValues={{ type: 'ssh', auth_mode: 'password', priority: 100 }}>
          <Form.Item name="type" label="渠道类型" rules={[{ required: true }]}>
            <Select
options={[
                 { value: 'ssh', label: 'SSH（Linux 远程命令）' },
                 { value: 'wac', label: 'Windows Admin Center' },
                 { value: 'baota', label: '宝塔面板' },
                 { value: 'prometheus', label: 'Prometheus / Node Exporter' },
                 { value: 'snmp', label: 'SNMP（网络设备）' },
                 { value: 'winrm', label: 'WinRM（Windows 远程管理）' },
                 { value: 'vsphere', label: 'vSphere / ESXi（ VMware 虚拟化管理）' },
                 { value: 'pve', label: 'Proxmox VE（开源虚拟化平台）' },
                 { value: '1panel', label: '1Panel（Linux 运维面板）' },
               ]}
            />
          </Form.Item>
          <Form.Item name="address" label="地址" rules={[{ required: true, message: '地址必填' }]}>
              <Input placeholder="SSH: 10.0.0.1:22  /  其余: https://host:port 或 host:port" />
          </Form.Item>
          <Form.Item shouldUpdate noStyle>
            {(f) => f.getFieldValue('type') === 'ssh' ? (
              <Form.Item name="auth_mode" label="接入方式" rules={[{ required: true }]}>
                <Select
                  options={[
                    { value: 'password', label: '密码直连' },
                    { value: 'generated_key', label: '平台生成密钥对（推荐）' },
                    { value: 'private_key', label: '用户自带私钥' },
                  ]}
                />
              </Form.Item>
            ) : f.getFieldValue('type') === 'baota' ? (
              <Form.Item name="auth_mode" label="接入方式" rules={[{ required: true }]}>
                <Select
                  options={[
                    { value: 'api_key', label: 'API Key 直连' },
                    { value: 'gateway', label: '面板引导生成' },
                  ]}
                />
              </Form.Item>
            ) : f.getFieldValue('type') === 'snmp' ? (
              <Form.Item name="auth_mode" label="SNMP 版本" rules={[{ required: true }]}>
                <Select
                  options={[
                    { value: 'community', label: 'Community V2c' },
                    { value: 'v3', label: 'SNMPv3（用户认证）' },
                  ]}
                />
              </Form.Item>
            ) : f.getFieldValue('type') === 'prometheus' ? (
              <Form.Item name="auth_mode" label="认证方式" rules={[{ required: true }]}>
                <Select
                  options={[
                    { value: 'none', label: '无需认证' },
                    { value: 'basic', label: 'Basic Auth（用户名:密码）' },
                    { value: 'bearer', label: 'Bearer Token' },
                  ]}
                />
              </Form.Item>
) : f.getFieldValue('type') === 'winrm' ? (
               <Form.Item name="auth_mode" label="认证方式" rules={[{ required: true }]}>
                 <Select
                   options={[
                     { value: 'basic', label: 'Basic 认证' },
                     { value: 'ntlm', label: 'NTLM 认证' },
                   ]}
                 />
               </Form.Item>
             ) : f.getFieldValue('type') === 'vsphere' ? (
               <Form.Item name="auth_mode" label="认证方式" rules={[{ required: true }]}>
                 <Select options={[{ value: 'password', label: '用户名 + 密码' }]} disabled />
               </Form.Item>
) : f.getFieldValue('type') === 'pve' ? (
                <Form.Item name="auth_mode" label="认证方式" rules={[{ required: true }]}>
                  <Select options={[{ value: 'password', label: '用户名 + 密码（如 root@pam）' }]} disabled />
                </Form.Item>
              ) : f.getFieldValue('type') === '1panel' ? (
                <Form.Item name="auth_mode" label="认证方式" initialValue="api_key" rules={[{ required: true }]}>
                  <Select options={[{ value: 'api_key', label: 'API Key（面板生成）' }]} disabled />
                </Form.Item>
              ) : (
              <Form.Item name="auth_mode" label="接入方式" rules={[{ required: true }]}>
                <Select options={[{ value: 'gateway', label: '网关凭据直连' }]} />
              </Form.Item>
            )}
          </Form.Item>
          <Form.Item name="username" label="用户名">
            <Input placeholder="SSH 登录用户 / PVE 用户（root@pam）/ 宝塔面板标识" />
          </Form.Item>
          <Form.Item name="secret" label="凭据（密码 / 私钥 / API Key）" rules={[{ required: true, message: '凭据必填' }]}>
            <Input.TextArea rows={3} placeholder="密码或私钥 PEM 内容或 API Key" />
          </Form.Item>
          <Form.Item name="priority" label="优先级（数字小优先）">
            <InputNumber min={1} max={999} style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
