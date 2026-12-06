import React, { useEffect, useState } from 'react';
import { Alert, Button, Empty, Form, Input, Modal, Popconfirm, Select, Space, Spin, Switch, Table, Tabs, message } from 'antd';
import {
  ApiOutlined, ArrowRightOutlined, CloudServerOutlined, CodeOutlined, DatabaseOutlined, DeploymentUnitOutlined,
  DingdingOutlined, GlobalOutlined, MailOutlined, NotificationOutlined, PlusOutlined, RadarChartOutlined,
  ReloadOutlined, SafetyCertificateOutlined, SearchOutlined, SendOutlined, SlackOutlined, WechatOutlined, WindowsOutlined,
} from '@ant-design/icons';
import { Link } from 'react-router-dom';
import client from '../api/client';
import PluginConfigFields from '../components/PluginConfigFields';
import ProbeDiagnostics from '../components/ProbeDiagnostics';
import { configDefaults, filterPlugins, pluginCategories, pluginConfig } from '../utils/pluginCatalog';
import '../styles/plugins.css';

const icons = {
  'probe-blackbox': DeploymentUnitOutlined, 'probe-http': GlobalOutlined, 'probe-tcp': ApiOutlined,
  'probe-ssl': SafetyCertificateOutlined, 'collector-ssh': CodeOutlined, 'collector-wac': WindowsOutlined,
  'probe-cert-expiry': SafetyCertificateOutlined,
  'collector-winrm': WindowsOutlined, 'collector-pve': DatabaseOutlined, 'notify-smtp': MailOutlined,
  'notify-webhook': ApiOutlined, 'notify-dingtalk': DingdingOutlined, 'notify-slack': SlackOutlined,
  'notify-wecom': WechatOutlined, 'notify-feishu': SendOutlined,
  probe: RadarChartOutlined, collector: CloudServerOutlined, notifier: NotificationOutlined,
};

function PluginCard({ plugin, onCreate }) {
  const Icon = icons[plugin.id] || icons[plugin.type] || ApiOutlined;
  const origin = { blackbox: 'Blackbox Exporter', prometheus_metric: 'Prometheus Exporter' }[plugin.driver] || '内置集成';
  let action = <Link to="/hosts" title="打开主机详情，在采集渠道中添加此插件">选择主机 <ArrowRightOutlined /></Link>;
  if (plugin.type === 'probe') {
    action = <Link to={`/probes?plugin=${encodeURIComponent(plugin.id)}`}>创建探测 <ArrowRightOutlined /></Link>;
  } else if (plugin.type === 'notifier') {
    action = <button type="button" onClick={() => onCreate(plugin)}>添加通知渠道 <ArrowRightOutlined /></button>;
  }
  return (
    <article className={`plugin-card plugin-kind-${plugin.type}`}>
      <div className="plugin-card-top">
        <span aria-hidden="true" className="plugin-icon"><Icon /></span>
        <span className="plugin-card-category">{pluginCategories[plugin.type] || plugin.type}</span>
      </div>
      <h2>{plugin.name}</h2>
      <p>{plugin.description}</p>
      <div className="plugin-card-footer">
        <span>{origin}</span>{action}
      </div>
    </article>
  );
}

export default function Plugins() {
  const [plugins, setPlugins] = useState([]);
  const [instances, setInstances] = useState([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [query, setQuery] = useState('');
  const [category, setCategory] = useState('all');
  const [tab, setTab] = useState('catalog');
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState(null);
  const [meta, setMeta] = useState(null);
  const [saving, setSaving] = useState(false);
  const [pending, setPending] = useState(null);
  const [form] = Form.useForm();
  const [notice, noticeHolder] = message.useMessage();

  const load = async () => {
    setLoading(true);
    try {
      const [catalog, channels] = await Promise.all([client.get()('/plugins'), client.get()('/plugins/instances')]);
      const priority = (item) => {
        if (item.probe_type === 'blackbox') return 0;
        if (item.driver) return 1;
        return { probe: 2, notifier: 3, collector: 4 }[item.type] ?? 5;
      };
      const ordered = [...catalog].sort((a, b) => priority(a) - priority(b));
      setPlugins(ordered);
      setInstances(channels);
      setLoadError('');
    } catch (error) {
      setLoadError(error.response?.data?.error || '插件目录或通知渠道加载失败，请重试');
    } finally { setLoading(false); }
  };
  useEffect(() => { load(); }, []);

  const openEditor = (plugin = null, instance = null) => {
    setEditing(instance);
    setMeta(plugin);
    form.resetFields();
    form.setFieldsValue({
      plugin_id: plugin?.id, name: instance?.name ?? '',
      config: { ...configDefaults(plugin), ...instance?.config },
    });
    setModalOpen(true);
  };

  const onSelectPlugin = (id) => {
    const next = plugins.find((p) => p.id === id);
    setMeta(next);
    form.setFieldValue('config', configDefaults(next));
  };

  const save = async () => {
    try {
      const values = await form.validateFields();
      const data = { plugin_id: meta.id, name: values.name?.trim(), config: pluginConfig(meta, values.config) };
      setSaving(true);
      if (editing) await client.put()(`/plugins/instances/${editing.id}`, data);
      else await client.post()('/plugins/instances', data);
      notice.success(editing ? '通知渠道已更新' : '通知渠道已创建');
      setModalOpen(false);
      setTab('channels');
      await load();
    } catch (error) {
      if (!error.errorFields) notice.error(error.response?.data?.error || '无法保存通知渠道');
    } finally { setSaving(false); }
  };

  const changeInstance = async (instance, action, enabled) => {
    setPending({ id: instance.id, action });
    const path = `/plugins/instances/${instance.id}`;
    try {
      if (action === 'test') {
        const result = await client.request('POST', `${path}/test`, { timeout: 30_000 });
        if (result.ok) notice.success('测试通知已发送');
        else notice.error(result.error || '测试失败');
        return;
      }
      if (action === 'delete') {
        await client.delete()(path);
        notice.success('通知渠道已删除');
      } else {
        await client.put()(path, { enabled });
      }
      await load();
    } catch (error) {
      notice.error(error.response?.data?.error || '通知渠道操作失败，请重试');
    } finally { setPending(null); }
  };

  const notifiers = plugins.filter((p) => p.type === 'notifier');
  const filtered = filterPlugins(plugins, category, query);
  const isPending = (row, action) => pending?.id === row.id && pending.action === action;
  const instanceColumns = [
    { title: '渠道名称', dataIndex: 'name' },
    { title: '插件', dataIndex: 'plugin_id', render: (id) => plugins.find((p) => p.id === id)?.name || id },
    {
      title: '启用', width: 78,
      render: (_, row) => <Switch size="small" aria-label={`启用 ${row.name}`} checked={row.enabled}
        disabled={Boolean(pending)} loading={isPending(row, 'toggle')} onChange={(v) => changeInstance(row, 'toggle', v)} />,
    },
    {
      title: '操作', width: 200,
      render: (_, row) => (
        <Space size={4}>
          <Button size="small" type="link" icon={<SendOutlined />} loading={isPending(row, 'test')}
            disabled={Boolean(pending)} onClick={() => changeInstance(row, 'test')}>测试</Button>
          <Button size="small" type="link" disabled={Boolean(pending)}
            onClick={() => openEditor(plugins.find((p) => p.id === row.plugin_id), row)}>编辑</Button>
          <Popconfirm title="确认删除此通知渠道？" onConfirm={() => changeInstance(row, 'delete')}>
            <Button size="small" type="link" danger disabled={Boolean(pending)} loading={isPending(row, 'delete')}>删除</Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <div className="plugin-library">
      {noticeHolder}
      <header className="page-header">
        <h1 className="page-title">插件中心</h1>
        <Space wrap>
          <Button icon={<ReloadOutlined />} onClick={load} loading={loading}>刷新</Button>
          <Button type="primary" icon={<PlusOutlined />} disabled={!notifiers.length} onClick={() => openEditor()}>添加通知渠道</Button>
        </Space>
      </header>
      {loadError && <Alert type="error" showIcon message={loadError} />}
      <Tabs activeKey={tab} onChange={setTab} items={[
        {
          key: 'catalog', label: `插件目录（${plugins.length}）`,
          children: (
            <section>
              <div className="plugin-toolbar">
                <div className="plugin-filters" role="group" aria-label="按插件类型筛选">
                  {[['all', '全部'], ...Object.entries(pluginCategories)].map(([key, label]) => (
                    <button type="button" key={key} aria-pressed={category === key}
                      onClick={() => setCategory(key)}>{label}</button>
                  ))}
                </div>
                <Input allowClear className="plugin-search" prefix={<SearchOutlined />} value={query}
                  onChange={(e) => setQuery(e.target.value)} placeholder="搜索名称、标识或用途" aria-label="搜索插件" />
              </div>
              <Spin spinning={loading}>
                {filtered.length > 0 ? (
                  <div className="plugin-grid">
                    {filtered.map((plugin) => <PluginCard key={plugin.id} plugin={plugin} onCreate={openEditor} />)}
                  </div>
                ) : !loading && !loadError && (
                  <Empty description={plugins.length ? '没有符合条件的插件' : '暂无可用插件'}>
                    {plugins.length > 0 && <Button onClick={() => { setQuery(''); setCategory('all'); }}>重置筛选</Button>}
                  </Empty>
                )}
              </Spin>
            </section>
          ),
        },
        {
          key: 'channels', label: `通知渠道（${instances.length}）`,
          children: <Table rowKey="id" loading={loading} dataSource={instances} columns={instanceColumns}
            pagination={false} scroll={{ x: 545 }} locale={{ emptyText: '暂无通知渠道' }} />,
        },
        { key: 'diagnostics', label: '探测诊断', children: <ProbeDiagnostics /> },
      ]} />
      <Modal title={editing ? '编辑通知渠道' : '添加通知渠道'} open={modalOpen} forceRender
        onOk={save} onCancel={() => setModalOpen(false)} okText="保存" cancelText="取消" confirmLoading={saving}>
        <Form form={form} layout="vertical">
          <Form.Item name="plugin_id" label="通知插件" rules={[{ required: true, message: '请选择通知插件' }]}>
            <Select placeholder="选择插件" disabled={Boolean(editing)} onChange={onSelectPlugin}
              options={notifiers.map((p) => ({ value: p.id, label: p.name }))} />
          </Form.Item>
          <Form.Item name="name" label="渠道名称"><Input maxLength={128} placeholder={meta?.name || '可选，默认使用插件名称'} /></Form.Item>
          <PluginConfigFields meta={meta} />
        </Form>
      </Modal>
    </div>
  );
}
