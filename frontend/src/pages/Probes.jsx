import React, { useCallback, useEffect, useState } from 'react';
import { Alert, Button, Empty, Form, Input, InputNumber, Modal, Popconfirm, Select, Space, Switch, Table, Tag, Tooltip, message } from 'antd';
import { BellOutlined, ClockCircleOutlined, PlayCircleOutlined, PlusOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons';
import { Link, useSearchParams } from 'react-router-dom';
import dayjs from 'dayjs';
import client from '../api/client';
import PluginConfigFields from '../components/PluginConfigFields';
import { useAuthStore } from '../store/auth';
import { configDefaults, pluginConfig, probeMeta, probeOptions } from '../utils/pluginCatalog';
import '../styles/plugins.css';

const states = {
  up: { label: '可用', color: 'success' },
  down: { label: '不可用', color: 'error' },
  error: { label: '执行异常', color: 'warning' },
  pending: { label: '尚未探测', color: 'default' },
};

function ProbeResult({ probe }) {
  const state = states[probe.last_status] || states.pending;
  return (
    <div className="probe-result">
      <Tag color={state.color}>{state.label}</Tag>
      {probe.last_error && <span>{probe.last_error}</span>}
    </div>
  );
}

function errorMessage(error, fallback) {
  return error.response?.data?.error || fallback;
}

export default function Probes() {
  const isAdmin = useAuthStore((state) => state.user?.role === 'admin');
  const [probes, setProbes] = useState([]);
  const [types, setTypes] = useState([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [typeError, setTypeError] = useState('');
  const [search, setSearch] = useState('');
  const [status, setStatus] = useState('all');
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState(null);
  const [saving, setSaving] = useState(false);
  const [pending, setPending] = useState(null);
  const [params, setParams] = useSearchParams();
  const [form] = Form.useForm();
  const [notice, noticeHolder] = message.useMessage();
  const selectedType = Form.useWatch('type', form);
  const meta = probeMeta(types, selectedType);
  const options = probeOptions(types);
  const pluginId = params.get('plugin');

  const load = async () => {
    setLoading(true);
    try {
      const response = await client.get()('/probes');
      setProbes(response);
      setLoadError('');
    } catch (error) {
      setLoadError(errorMessage(error, '无法加载探测列表，请刷新重试'));
    } finally { setLoading(false); }
  };

  const loadTypes = async () => {
    try {
      const response = await client.get()('/probes/types');
      setTypes(response);
      setTypeError(response.length ? '' : '暂无已注册的探测类型');
    } catch (error) {
      setTypeError(errorMessage(error, '无法加载探测类型，请刷新重试'));
    }
  };

  useEffect(() => { load(); loadTypes(); }, []);

  const openEditor = useCallback((probe = null, preferredType = '') => {
    const type = probe?.type || preferredType || types[0]?.probe_type;
    setEditing(probe);
    form.resetFields();
    form.setFieldsValue({
      name: probe?.name ?? '', type, target: probe?.target ?? '', timeout_sec: probe?.timeout_sec || 10,
      expected_code: probe?.expected_code ?? 0, alert_enabled: probe?.alert_enabled ?? false,
      config: { ...configDefaults(probeMeta(types, type)), ...probe?.config },
    });
    setModalOpen(true);
  }, [form, types]);

  useEffect(() => {
    if (!pluginId || !types.length) return;
    const requested = types.find((item) => item.id === pluginId);
    if (requested) openEditor(null, requested.probe_type);
    else notice.warning('此探测插件当前不可用');
    const next = new URLSearchParams(params);
    next.delete('plugin');
    setParams(next, { replace: true });
  }, [pluginId, params, types, openEditor, setParams, notice]);

  const switchType = (type) => {
    form.setFieldValue('config', configDefaults(probeMeta(types, type)));
    form.setFieldValue('expected_code', 0);
  };

  const handleSave = async () => {
    try {
      const values = await form.validateFields();
      const configuration = {
        ...values, config: pluginConfig(meta, values.config),
        expected_code: meta.supports_expected_code ? values.expected_code ?? 0 : 0,
      };
      setSaving(true);
      if (editing) await client.put()(`/probes/${editing.id}`, configuration);
      else await client.post()('/probes', configuration);
      notice.success(editing ? '探测已更新' : '探测已创建');
      setModalOpen(false);
      await load();
    } catch (error) {
      if (!error.errorFields) notice.error(errorMessage(error, '无法保存探测'));
    } finally { setSaving(false); }
  };

  const handleDelete = async (id) => {
    setPending({ id, action: 'delete' });
    try {
      await client.delete()(`/probes/${id}`);
      notice.success('探测已删除');
      await load();
    } catch (error) {
      notice.error(errorMessage(error, '无法删除探测'));
    } finally { setPending(null); }
  };

  const handleToggle = async (id, enabled) => {
    setPending({ id, action: 'toggle' });
    try {
      const updated = await client.put()(`/probes/${id}`, { enabled });
      setProbes((previous) => previous.map((probe) => probe.id === id ? updated : probe));
    } catch (error) {
      notice.error(errorMessage(error, '无法更新探测状态'));
    } finally { setPending(null); }
  };

  const handleRun = async (probe) => {
    setPending({ id: probe.id, action: 'run' });
    try {
      const result = await client.request('POST', `/probes/${probe.id}/run`, { timeout: 70_000 });
      if (!result.up) notice.error(result.error || '目标不可用');
      else if (probe.type === 'ssl' && result.ssl_issues > 0) notice.warning(`证书将在 ${result.ssl_issues} 天内到期`);
      else notice.success(`探测成功（${result.latency_ms} ms）`);
    } catch (error) {
      notice.error(errorMessage(error, '无法执行探测'));
    } finally {
      await load();
      setPending(null);
    }
  };

  const visible = probes.filter((probe) => {
    const term = search.trim().toLowerCase();
    const text = [probe.name, probe.target, probe.type, probeMeta(types, probe.type)?.name].join(' ').toLowerCase();
    return (status === 'all' || (probe.last_status || 'pending') === status) && text.includes(term);
  });
  const isPending = (id, action) => pending?.id === id && pending.action === action;
  const runActions = (probe) => (
    <Space size={4}>
      <Button type="link" size="small" icon={<PlayCircleOutlined />} disabled={!probe.enabled || Boolean(pending)}
        loading={isPending(probe.id, 'run')} onClick={() => handleRun(probe)}>探测</Button>
      <Button type="link" size="small" disabled={Boolean(pending) || !probeMeta(types, probe.type)}
        onClick={() => openEditor(probe)}>编辑</Button>
      <Popconfirm title="确认删除此探测？" description="引用此探测的定时任务将无法运行。"
        onConfirm={() => handleDelete(probe.id)} disabled={Boolean(pending)}>
        <Button type="link" danger size="small" disabled={Boolean(pending)} loading={isPending(probe.id, 'delete')}>删除</Button>
      </Popconfirm>
    </Space>
  );
  const columns = [
    {
      title: '探测目标', key: 'target', width: 230,
      render: (_, probe) => (
        <div className="probe-identity">
          <strong>{probe.name} {probe.alert_enabled && <Tooltip title="已开启故障与恢复通知"><BellOutlined aria-label="已开启故障与恢复通知" /></Tooltip>}</strong>
          <span title={probe.target}>{probe.target}</span>
        </div>
      ),
    },
    { title: '类型', dataIndex: 'type', width: 165, render: (type) => options.find((item) => item.value === type)?.label || type },
    { title: '最近结果', key: 'status', width: 190, render: (_, probe) => <ProbeResult probe={probe} /> },
    {
      title: '最近探测', key: 'time', width: 148,
      render: (_, probe) => (
        <div className="probe-identity">
          {probe.last_run_at ? <time dateTime={probe.last_run_at}>{dayjs(probe.last_run_at).format('MM-DD HH:mm:ss')}</time> : '—'}
          {probe.last_run_at && probe.last_status !== 'error' && <span>{probe.last_latency_ms} ms</span>}
        </div>
      ),
    },
    {
      title: '启用', dataIndex: 'enabled', width: 62,
      render: (enabled, probe) => <Switch size="small" checked={enabled} disabled={Boolean(pending)}
        loading={isPending(probe.id, 'toggle')} onChange={(value) => handleToggle(probe.id, value)}
        aria-label={`启用探测 ${probe.name}`} />,
    },
    { title: '操作', key: 'action', width: 184, render: (_, probe) => runActions(probe) },
  ];

  let targetPlaceholder = 'example.com:443';
  if (meta?.supports_expected_code) targetPlaceholder = 'https://example.com/health';
  if (meta?.driver === 'prometheus_metric') targetPlaceholder = 'https://exporter.example.com/metrics';
  if (meta?.driver === 'blackbox') targetPlaceholder = '填写所选模块使用的 URL、主机名或地址';

  return (
    <div className="probe-page">
      {noticeHolder}
      <header className="page-header">
        <h1 className="page-title">可用性探测</h1>
        <Space wrap>
          {isAdmin && <Link className="probe-schedule-link" to="/cron-jobs"><ClockCircleOutlined /> 定时任务</Link>}
          <Button icon={<ReloadOutlined />} onClick={() => { load(); loadTypes(); }} loading={loading} disabled={Boolean(pending)}>刷新</Button>
          <Button type="primary" icon={<PlusOutlined />} disabled={!types.length} onClick={() => openEditor()}>新建探测</Button>
        </Space>
      </header>
      {loadError && <Alert type="error" showIcon message={loadError} />}
      {typeError && <Alert type="warning" showIcon message={typeError} />}
      <div className="probe-toolbar">
        <Input allowClear prefix={<SearchOutlined />} placeholder="搜索名称、目标或类型" aria-label="搜索探测"
          value={search} onChange={(event) => setSearch(event.target.value)} />
        <Select aria-label="筛选最近结果" value={status} onChange={setStatus}
          options={[{ value: 'all', label: '所有结果' }, ...Object.entries(states).map(([value, s]) => ({ value, label: s.label }))]} />
      </div>
      <Table columns={columns} dataSource={visible} rowKey="id" loading={loading} size="middle" scroll={{ x: 870 }}
        pagination={{ pageSize: 20, hideOnSinglePage: true }}
        locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={probes.length ? '没有符合条件的探测' : '暂无探测'} /> }} />
      <Modal title={editing ? '编辑可用性探测' : '新建可用性探测'} open={modalOpen} onOk={handleSave}
        onCancel={() => setModalOpen(false)} confirmLoading={saving} okText="保存" cancelText="取消" width={540} forceRender>
        <Form form={form} layout="vertical">
          <Form.Item name="type" label="探测插件" rules={[{ required: true, message: '请选择探测类型' }]}>
            <Select showSearch optionFilterProp="label" options={options} onChange={switchType} />
          </Form.Item>
          <Form.Item name="name" label="名称" rules={[{ required: true, whitespace: true, message: '请输入探测名称' }]}>
            <Input maxLength={128} placeholder="例如支付接口或生产数据库" />
          </Form.Item>
          <Form.Item name="target" label={meta?.driver === 'prometheus_metric' ? 'Exporter 指标地址' : '探测目标'}
            rules={[{ required: true, whitespace: true, message: '请输入探测目标' }]}>
            <Input maxLength={256} placeholder={targetPlaceholder} />
          </Form.Item>
          <PluginConfigFields meta={meta} />
          {meta?.supports_expected_code && (
            <Form.Item name="expected_code" label="预期 HTTP 状态码" extra="填 0 时接受任意状态码。" validateTrigger="onBlur"
              rules={[{ validator: (_, value) => !value || (Number.isInteger(value) && value >= 100 && value <= 599)
                ? Promise.resolve() : Promise.reject(new Error('请输入 0 或 100 到 599 的整数')) }]}>
              <InputNumber min={0} max={599} precision={0} style={{ width: '100%' }} />
            </Form.Item>
          )}
          <Form.Item name="timeout_sec" label="超时（秒）" rules={[{ required: true, message: '请输入超时时间' }]}>
            <InputNumber min={1} max={60} precision={0} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item name="alert_enabled" label="故障与恢复通知" valuePropName="checked"
            extra="连续两次定时探测失败时，通过本租户已启用的通知渠道提醒一次，恢复后再提醒一次。手动探测仅更新结果。">
            <Switch />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
