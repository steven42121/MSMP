import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Alert, Button, Form, Input, Modal, Popconfirm, Select, Space, Switch, Table, Tag, Typography, message } from 'antd';
import { EditOutlined, HistoryOutlined, PlayCircleOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import { Link, useSearchParams } from 'react-router-dom';
import dayjs from 'dayjs';
import client from '../api/client';
import { probeMeta } from '../utils/pluginCatalog';
import { useAuthStore } from '../store/auth';

const { Text } = Typography;
function targetKey(type, id) {
  return `${type}:${id}`;
}

function errorMessage(error, fallback) {
  const detail = error.response?.data?.error;
  if (typeof detail === 'string' && detail) return detail;
  if (error.code === 'ERR_BACKEND_UNAVAILABLE') return error.message;
  if (error.code === 'ECONNABORTED' || error.code === 'ETIMEDOUT') return '请求超时，请刷新查看最新状态';
  return fallback;
}

function formatTime(value) {
  if (!value) return '—';
  const time = dayjs(value);
  if (!time.isValid() || time.year() <= 1) return '—';
  return <span title={time.format('YYYY-MM-DD HH:mm:ss')}>{time.format('MM-DD HH:mm:ss')}</span>;
}

function resultTag(status, targetType) {
  if (status === 'success') return <Tag color="success">{targetType === 'backup' ? '已检查' : '成功'}</Tag>;
  if (status === 'failed') return <Tag color="error">失败</Tag>;
  return <Text type="secondary">—</Text>;
}

function CronJobEditor({ job, groups, initialTarget, initialName, onClose, onSave }) {
  const [form] = Form.useForm();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const options = groups.flatMap((group) => group.options);
  const requestedTarget = job ? targetKey(job.target_type, job.target_id) : initialTarget;
  const canSave = options.length > 0;

  const save = async (values) => {
    setError('');
    setSaving(true);
    try {
      const [type, id] = values.target.split(':');
      const payload = {
        name: values.name.trim(),
        expression: values.expression.trim(),
        description: values.description?.trim() || '',
        target_type: type,
        target_id: Number(id),
        enabled: values.enabled,
      };
      const updated = job
        ? await client.put()(`/cron-jobs/${job.id}`, payload)
        : await client.post()('/cron-jobs', payload);
      onSave(updated);
    } catch (err) {
      setError(errorMessage(err, '保存任务失败，请重试'));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      open
      title={job ? '编辑定时任务' : '新建定时任务'}
      width={520}
      onOk={form.submit}
      onCancel={onClose}
      okText="保存"
      confirmLoading={saving}
      okButtonProps={{ disabled: !canSave }}
      cancelButtonProps={{ disabled: saving }}
      closable={!saving}
      keyboard={!saving}
      maskClosable={!saving}
    >
      {error && <Alert showIcon type="error" message={error} style={{ marginBottom: 16 }} />}
      {!canSave && (
        <Alert
          showIcon
          type="info"
          message={<>请先创建 <Link to="/probes">可用性探测</Link> 或 <Link to="/backup-probes">备份策略</Link>。</>}
          style={{ marginBottom: 16 }}
        />
      )}
      <Form
        form={form}
        layout="vertical"
        disabled={saving}
        onFinish={save}
        initialValues={{
          name: job?.name ?? initialName,
          expression: job?.expression || (initialTarget ? 'CRON_TZ=Asia/Shanghai 0 30 8 * * *' : undefined),
          description: job?.description,
          target: options.some(({ value }) => value === requestedTarget) ? requestedTarget : undefined,
          enabled: job?.enabled ?? true,
        }}
      >
        <Form.Item name="name" label="名称" rules={[{ required: true, whitespace: true, message: '请输入任务名称' }]}>
          <Input maxLength={128} placeholder="如：每天检查服务可用性" />
        </Form.Item>
        <Form.Item name="target" label="运行目标" rules={[{ required: true, message: '请选择运行目标' }]}>
          <Select showSearch optionFilterProp="label" options={groups} placeholder="选择可用性探测或备份策略" />
        </Form.Item>
        <Form.Item
          name="expression"
          label="Cron 表达式"
          rules={[{ required: true, whitespace: true, message: '请输入 Cron 表达式' }]}
          extra="秒 分 时 日 月 周，默认 UTC。例：CRON_TZ=Asia/Shanghai 0 30 8 * * * 表示每天北京时间 08:30。"
        >
          <Input maxLength={64} placeholder="0 30 8 * * *" />
        </Form.Item>
        <Form.Item name="description" label="描述">
          <Input.TextArea rows={2} />
        </Form.Item>
        <Form.Item name="enabled" label="启用计划" valuePropName="checked">
          <Switch aria-label="启用计划" />
        </Form.Item>
      </Form>
    </Modal>
  );
}

function RunHistory({ job, onClose }) {
  const [entries, setEntries] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  useEffect(() => {
    const controller = new AbortController();
    client.request('GET', `/cron-jobs/${job.id}/logs`, { signal: controller.signal })
      .then((rows) => {
        if (!controller.signal.aborted) setEntries(Array.isArray(rows) ? rows : []);
      })
      .catch((err) => {
        if (!controller.signal.aborted) setError(errorMessage(err, '加载执行记录失败，请重试'));
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [job.id]);

  const columns = [
    { title: '开始时间', dataIndex: 'started_at', width: 145, render: formatTime },
    { title: '结束时间', dataIndex: 'finished_at', width: 145, render: formatTime },
    { title: '状态', dataIndex: 'status', width: 75, render: (status) => resultTag(status, job.target_type) },
    { title: '结果', dataIndex: 'result', render: (result) => result || '—' },
  ];

  return (
    <Modal open title={`执行记录 · ${job.name}`} onCancel={onClose} footer={null} width={740}>
      {error ? <Alert showIcon type="error" message={error} /> : (
        <Table
          columns={columns}
          dataSource={entries}
          rowKey="id"
          loading={loading}
          pagination={false}
          size="small"
          scroll={{ x: 550 }}
          locale={{ emptyText: '暂无执行记录' }}
        />
      )}
    </Modal>
  );
}

function CronWorkspace() {
  const [jobs, setJobs] = useState([]);
  const [probes, setProbes] = useState(null);
  const [probeTypes, setProbeTypes] = useState([]);
  const [policies, setPolicies] = useState(null);
  const [loading, setLoading] = useState(true);
  const [jobsError, setJobsError] = useState('');
  const [targetsError, setTargetsError] = useState('');
  const [editor, setEditor] = useState(null);
  const [history, setHistory] = useState(null);
  const [pending, setPending] = useState(null);
  const [notifications, notificationContext] = message.useMessage();
  const activeLoad = useRef(null);
  const openPolicy = useRef('');
  const openJob = useRef('');
  const [params, setParams] = useSearchParams();
  const requestedPolicyID = params.get('target_type') === 'backup' ? params.get('target_id') : null;
  const requestedJobID = params.get('job_id');

  const load = useCallback(async () => {
    activeLoad.current?.abort();
    const controller = new AbortController();
    activeLoad.current = controller;
    setLoading(true);
    const options = { signal: controller.signal };
    const [jobResult, probeResult, typeResult, policyResult] = await Promise.allSettled([
      client.request('GET', '/cron-jobs', options),
      client.request('GET', '/probes', options),
      client.request('GET', '/probes/types', options),
      client.request('GET', '/backup-policies', options),
    ]);
    if (controller.signal.aborted) return;
    if (jobResult.status === 'fulfilled') {
      setJobs(Array.isArray(jobResult.value) ? jobResult.value : []);
      setJobsError('');
    } else {
      setJobsError(errorMessage(jobResult.reason, '加载定时任务失败，请刷新重试'));
    }
    if (probeResult.status === 'fulfilled') {
      setProbes(Array.isArray(probeResult.value) ? probeResult.value : []);
    }
    if (typeResult.status === 'fulfilled') {
      setProbeTypes(Array.isArray(typeResult.value) ? typeResult.value : []);
    }
    if (policyResult.status === 'fulfilled') {
      setPolicies(Array.isArray(policyResult.value) ? policyResult.value : []);
    }
    const targetErrors = [
      [probeResult, '加载可用性探测失败'],
      [typeResult, '加载探测类型失败'],
      [policyResult, '加载备份策略失败'],
    ].filter(([result]) => result.status === 'rejected').map(([result, fallback]) => errorMessage(result.reason, fallback));
    setTargetsError(targetErrors.join('，'));
    setLoading(false);
  }, []);

  useEffect(() => {
    load();
    return () => activeLoad.current?.abort();
  }, [load]);

  const probesByID = new Map((probes || []).map((probe) => [probe.id, probe]));
  const policiesByID = new Map((policies || []).map((policy) => [policy.id, policy]));
  const selectedPolicy = policies?.find((policy) => String(policy.id) === requestedPolicyID);
  const matchingJobs = requestedPolicyID
    ? jobs.filter((job) => job.target_type === 'backup' && String(job.target_id) === requestedPolicyID)
    : jobs;
  const requestedJob = matchingJobs.find((job) => String(job.id) === requestedJobID);
  useEffect(() => {
    if (!requestedJobID) {
      openJob.current = '';
      return;
    }
    if (!loading && !jobsError && requestedJob && openJob.current !== requestedJobID) {
      openJob.current = requestedJobID;
      setHistory(requestedJob);
    }
  }, [loading, jobsError, requestedJob, requestedJobID]);
  useEffect(() => {
    if (!requestedPolicyID) {
      openPolicy.current = '';
      return;
    }
    if (loading || jobsError || !selectedPolicy || openPolicy.current === requestedPolicyID) return;
    openPolicy.current = requestedPolicyID;
    if (matchingJobs.length === 0) setEditor({});
  }, [loading, jobsError, selectedPolicy, requestedPolicyID, matchingJobs.length]);

  const isAvailableProbe = (probe) => probe?.enabled && Boolean(probeMeta(probeTypes, probe.type));
  const groups = [
    {
      label: '可用性探测',
      options: (probes || []).filter(isAvailableProbe).map((probe) => ({
        value: targetKey('probe', probe.id), label: `${probe.name} · ${probe.target}`,
      })),
    },
    {
      label: '备份探测',
      options: (policies || []).map((policy) => ({
        value: targetKey('backup', policy.id), label: `${policy.name} · ${policy.max_age_hours} 小时`,
      })),
    },
  ].filter((group) => group.options.length);
  const canRun = (job) => job.target_type === 'backup'
    ? policiesByID.has(job.target_id)
    : job.target_type === 'probe' && isAvailableProbe(probesByID.get(job.target_id));
  const updateJob = (job) => setJobs((rows) => (
    rows.some(({ id }) => id === job.id)
      ? rows.map((row) => row.id === job.id ? job : row)
      : [job, ...rows]
  ));

  const withPending = async (id, action, run, fallback) => {
    setPending({ id, action });
    try {
      await run();
    } catch (err) {
      notifications.error(errorMessage(err, fallback));
    } finally {
      setPending(null);
    }
  };

  const toggle = (job, enabled) => withPending(job.id, 'toggle', async () => {
    updateJob(await client.put()(`/cron-jobs/${job.id}`, { enabled }));
    notifications.success(enabled ? '计划已启用' : '计划已暂停');
  }, '修改计划状态失败，请重试');

  const runJob = (job) => withPending(job.id, 'run', async () => {
    const updated = await client.request('POST', `/cron-jobs/${job.id}/run`, { timeout: 85_000 });
    updateJob(updated);
    if (updated.last_status === 'success') {
      notifications.success(job.target_type === 'backup' ? '已读取备份证据' : '探测成功');
    } else {
      notifications.error(updated.last_error || '检查失败');
    }
  }, '运行任务失败，请重试');

  const deleteJob = (job) => withPending(job.id, 'delete', async () => {
    await client.delete()(`/cron-jobs/${job.id}`);
    setJobs((rows) => rows.filter(({ id }) => id !== job.id));
    notifications.success('任务已删除');
  }, '删除任务失败，请重试');

  const columns = [
    {
      title: '任务名称', dataIndex: 'name', width: 160,
      render: (name, job) => (
        <Space direction="vertical" size={0} style={{ maxWidth: '100%' }}>
          <Text strong>{name}</Text>
          {job.description && <Text type="secondary" ellipsis={{ tooltip: job.description }} style={{ maxWidth: 145 }}>{job.description}</Text>}
        </Space>
      ),
    },
    {
      title: '探测目标', key: 'target', width: 165,
      render: (_, job) => {
        if (job.target_type === 'backup') {
          const policy = policiesByID.get(job.target_id);
          if (!policy) return <Text type="secondary">{policies ? '策略已删除' : `备份策略 #${job.target_id}`}</Text>;
          return <Link to={`/backup-probes?policy=${policy.id}`}>{policy.name}</Link>;
        }
        if (job.target_type !== 'probe') return <Tag>旧类型，需重新绑定</Tag>;
        const probe = probesByID.get(job.target_id);
        if (!probe) return <Text type="secondary">{probes ? '探测已删除' : `探测 #${job.target_id}`}</Text>;
        return (
          <Space direction="vertical" size={0} style={{ maxWidth: '100%' }}>
            <Text ellipsis={{ tooltip: probe.target }} style={{ maxWidth: 150 }}>{probe.name}</Text>
            {!probe.enabled && <Text type="secondary">探测已停用</Text>}
            {!probeMeta(probeTypes, probe.type) && <Text type="secondary">类型不受支持</Text>}
          </Space>
        );
      },
    },
    { title: 'Cron 表达式', dataIndex: 'expression', width: 165, render: (value) => <Text code style={{ whiteSpace: 'normal' }}>{value}</Text> },
    {
      title: '启用计划', dataIndex: 'enabled', width: 85,
      render: (enabled, job) => (
        <Switch
          size="small"
          aria-label={`启用计划 ${job.name}`}
          checked={enabled}
          loading={pending?.id === job.id && pending.action === 'toggle'}
          disabled={loading || Boolean(pending) || (!enabled && !canRun(job))}
          onChange={(next) => toggle(job, next)}
        />
      ),
    },
    { title: '下次运行', dataIndex: 'next_run_at', width: 120, render: (value, job) => job.enabled && (job.target_type === 'probe' || job.target_type === 'backup') ? formatTime(value) : '—' },
    { title: '上次运行', dataIndex: 'last_run_at', width: 120, render: formatTime },
    {
      title: '上次结果', dataIndex: 'last_status', width: 145,
      render: (status, job) => (
        <Space direction="vertical" size={0}>
          {resultTag(status, job.target_type)}
          {status === 'failed' && job.last_error && <Text type="secondary" ellipsis={{ tooltip: job.last_error }} style={{ maxWidth: 128 }}>{job.last_error}</Text>}
        </Space>
      ),
    },
    {
      title: '操作', key: 'action', width: 245,
      render: (_, job) => {
        const busy = loading || Boolean(pending);
        return (
          <Space size={0} wrap>
            <Button type="link" size="small" icon={<EditOutlined />} disabled={busy} onClick={() => setEditor({ job })}>编辑</Button>
            <Button type="link" size="small" icon={<PlayCircleOutlined />} disabled={busy || !canRun(job)} loading={pending?.id === job.id && pending.action === 'run'} onClick={() => runJob(job)}>立即运行</Button>
            <Button type="link" size="small" icon={<HistoryOutlined />} onClick={() => setHistory(job)}>记录</Button>
            <Popconfirm title={`删除任务「${job.name}」？`} onConfirm={() => deleteJob(job)} disabled={busy}>
              <Button type="link" danger size="small" disabled={busy} loading={pending?.id === job.id && pending.action === 'delete'}>删除</Button>
            </Popconfirm>
          </Space>
        );
      },
    },
  ];

  return (
    <div>
      {notificationContext}
      <div className="page-header" style={{ marginBottom: 16 }}>
        <div className="page-title">定时任务</div>
        <Space wrap>
          <Button icon={<ReloadOutlined />} onClick={load} loading={loading} disabled={Boolean(pending)}>刷新</Button>
          <Button type="primary" icon={<PlusOutlined />} disabled={loading || Boolean(pending)} onClick={() => setEditor({})}>新建任务</Button>
        </Space>
      </div>
      {jobsError && <Alert showIcon type="error" message={jobsError} style={{ marginBottom: 12 }} />}
      {targetsError && <Alert showIcon type="warning" message={targetsError} style={{ marginBottom: 12 }} />}
      {requestedPolicyID && !loading && (
        <Alert
          type="info"
          showIcon
          message={selectedPolicy ? `备份策略 · ${selectedPolicy.name}` : '当前链接的备份策略不可用'}
          action={<Button size="small" onClick={() => setParams({}, { replace: true })}>显示全部任务</Button>}
          style={{ marginBottom: 12 }}
        />
      )}
      <Table
        columns={columns}
        dataSource={matchingJobs}
        rowKey="id"
        loading={loading}
        size="small"
        pagination={{ pageSize: 20 }}
        scroll={{ x: 1120 }}
        locale={{ emptyText: jobsError ? '暂时无法加载定时任务' : '暂无定时任务' }}
      />
      {editor && (
        <CronJobEditor
          job={editor.job}
          groups={groups}
          initialTarget={selectedPolicy && targetKey('backup', selectedPolicy.id)}
          initialName={selectedPolicy && `备份检查 · ${selectedPolicy.name}`.slice(0, 128)}
          onClose={() => setEditor(null)}
          onSave={(job) => {
            updateJob(job);
            notifications.success(editor.job ? '任务已更新' : '任务已创建');
            setEditor(null);
          }}
        />
      )}
      {history && <RunHistory key={history.id} job={history} onClose={() => setHistory(null)} />}
    </div>
  );
}


export default function CronJobs() {
  const tenant = useAuthStore((state) => state.tenant?.id);
  return <CronWorkspace key={tenant} />;
}
