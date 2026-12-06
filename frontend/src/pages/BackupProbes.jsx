import React, { useEffect, useRef, useState } from 'react';
import {
  Alert, Button, Form, Grid, Input, InputNumber, Modal, Popconfirm, Select, Spin, Switch, Table, Tabs, Tag, message,
} from 'antd';
import {
  CheckCircleOutlined,
  ClockCircleOutlined,
  CloudServerOutlined,
  DatabaseOutlined,
  ExclamationCircleOutlined,
  PlayCircleOutlined,
  PlusOutlined,
  QuestionCircleOutlined,
  ReloadOutlined,
  SyncOutlined,
} from '@ant-design/icons';
import { Link, useSearchParams } from 'react-router-dom';
import client from '../api/client';
import { useAuthStore } from '../store/auth';
import './backup-probes.css';

const platforms = { pve: 'Proxmox VE', vsphere: 'VMware ESXi / vCenter' };
const states = {
  fresh: { label: '时限内', icon: CheckCircleOutlined, color: 'green' },
  stale: { label: '已超时', icon: ClockCircleOutlined, color: 'orange' },
  missing: { label: '未发现备份', icon: ExclamationCircleOutlined, color: 'red' },
  unknown: { label: '无法确认', icon: QuestionCircleOutlined, color: 'default' },
};
const dateFormat = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'medium', timeStyle: 'medium', hour12: false });

function localTime(value) {
  const timestamp = value ? Date.parse(value) : NaN;
  return Number.isNaN(timestamp) ? '—' : dateFormat.format(timestamp);
}

function targetKey(target) {
  return `${target.platform}/${target.host_uuid}`;
}

function errorMessage(error, fallback) {
  return error?.response?.data?.error || fallback;
}

function StatusTag({ status }) {
  const { label, icon: Icon, color } = states[status] || states.unknown;
  return (
    <Tag icon={<Icon />} color={color}>
      {label}
    </Tag>
  );
}

function EvidenceReport({ report, target }) {
  const [status, setStatus] = useState('');
  const compact = !Grid.useBreakpoint().md;
  const items = report.items;
  const count = reportCounts(items);
  const filtered = status
    ? items.filter((item) => (states[item.status] ? item.status : 'unknown') === status)
    : items;
  const evidence = (item) => (
    <div className="backup-evidence">
      <span>{item.evidence || item.detail || '暂无凭据'}</span>
      {item.evidence && item.detail && <small>{item.detail}</small>}
    </div>
  );
  const guest = (item) => (
    <div className="backup-guest">
      <strong>{item.name || item.id}</strong>
      {item.id !== item.name && <small>{item.id}</small>}
    </div>
  );
  const columns = compact
    ? [
        {
          title: '对象与备份记录',
          key: 'guest',
          render: (_, item) => (
            <div className="backup-mobile-item">
              <div>
                {guest(item)}
                <StatusTag status={item.status} />
              </div>
              <small>最近备份　{localTime(item.last_backup_at)}</small>
              {evidence(item)}
            </div>
          ),
        },
      ]
    : [
        { title: '虚拟机 / 容器', key: 'guest', render: (_, item) => guest(item), width: '22%' },
        { title: '状态', dataIndex: 'status', width: 124, render: (value) => <StatusTag status={value} /> },
        { title: '最近备份', dataIndex: 'last_backup_at', width: '23%', render: localTime },
        { title: '探测依据', key: 'evidence', render: (_, item) => evidence(item) },
      ];
  return (
    <section aria-label="探测结果" className="backup-report">
      <header className="backup-section-title">
        <div>
          <h2>探测结果</h2>
          <p>
            {target.hostname || target.host_uuid} · {platforms[report.platform]} · 时限 {report.max_age_hours} 小时
          </p>
        </div>
        <span>检查于 {localTime(report.checked_at)}</span>
      </header>
      {report.warnings?.length > 0 && (
        <Alert
          type="warning"
          showIcon
          message="部分信息需要确认"
          description={
            <ul className="backup-warnings">
              {report.warnings.map((warning, i) => (
                <li key={i}>{warning}</li>
              ))}
            </ul>
          }
        />
      )}
      <div className="backup-stats" aria-label="按备份状态筛选">
        {Object.entries(states).map(([key, { label, icon: Icon }]) => (
          <button
            key={key}
            type="button"
            className={`backup-stat state-${key}`}
            aria-pressed={status === key}
            title={`筛选${label}的对象`}
            onClick={() => setStatus(status === key ? '' : key)}
          >
            <span>
              <Icon />
              {label}
            </span>
            <strong>{count[key]}</strong>
          </button>
        ))}
      </div>
      <div className="backup-table-header">
        <div>
          <b>{status ? states[status].label : '全部对象'}</b>
          <span>{filtered.length} 个对象</span>
        </div>
        {status && (
          <Button type="link" size="small" onClick={() => setStatus('')}>
            清除筛选
          </Button>
        )}
      </div>
      <Table
        size="small"
        rowKey="id"
        columns={columns}
        dataSource={filtered}
        pagination={{ pageSize: 15, showSizeChanger: false, hideOnSinglePage: true }}
        locale={{ emptyText: status ? '没有符合该状态的对象' : '当前渠道没有返回可见的虚拟机或容器' }}
      />
      {report.source && <p className="backup-source">数据来源　{report.source}</p>}
    </section>
  );
}

function TargetProbe({ target }) {
  const [hours, setHours] = useState(24);
  const [report, setReport] = useState(null);
  const [error, setError] = useState('');
  const [running, setRunning] = useState(false);
  const request = useRef(null);
  useEffect(() => () => request.current?.abort(), []);
  const canRun = Number.isInteger(hours) && hours >= 1 && hours <= 8760;

  async function run() {
    if (!canRun || running) return;
    const controller = new AbortController();
    request.current = controller;
    setRunning(true);
    setError('');
    setReport(null);
    try {
      const result = await client.request('GET', `/hosts/${encodeURIComponent(target.host_uuid)}/backup-probe`, {
        params: { platform: target.platform, max_age_hours: hours },
        timeout: 50000,
        signal: controller.signal,
      });
      if (!Array.isArray(result?.items)) throw new Error('Invalid backup report');
      if (!controller.signal.aborted) setReport(result);
    } catch (err) {
      if (!controller.signal.aborted) setError(errorMessage(err, '探测未完成，请检查网络和采集渠道后重试。'));
    } finally {
      if (!controller.signal.aborted) setRunning(false);
    }
  }
  return (
    <>
      <div className="backup-run">
        <div>
          <label htmlFor="backup-hours">备份时限（小时）</label>
          <InputNumber
            id="backup-hours"
            aria-label="备份时限（小时）"
            value={hours}
            min={1}
            max={8760}
            step={1}
            disabled={running}
            onChange={(value) => {
              setHours(value);
              setReport(null);
              setError('');
            }}
          />
        </div>
        <Button
          type="primary"
          icon={report ? <ReloadOutlined /> : <SyncOutlined />}
          loading={running}
          disabled={!canRun}
          onClick={run}
        >
          {running ? '正在探测' : report ? '重新探测' : '运行探测'}
        </Button>
      </div>
      <div className="backup-platform-note">
        <DatabaseOutlined />
        {target.platform === 'vsphere' ? (
          <span>
            探测读取备份工具在成功后写入虚拟机高级设置 <code>guestinfo.msmp.lastSuccessfulBackup</code> 的 RFC3339
            时间。仅有虚拟机快照时，结果为「无法确认」。
          </span>
        ) : (
          <span>探测读取备份存储中与虚拟机或容器匹配的归档，并按最近归档时间判断是否超过时限。</span>
        )}
      </div>
      {running && (
        <div role="status" className="backup-loading">
          <Spin size="small" /> 正在读取 {platforms[target.platform]} 备份记录…
        </div>
      )}
      {error && <Alert showIcon type="error" message="无法完成备份探测" description={error} />}
      {report && <EvidenceReport report={report} target={target} />}
    </>
  );
}

function ManualProbe({ targets, error, selected, onSelect, onRefresh }) {
  const active = targets?.find((target) => targetKey(target) === selected) || (!selected && targets?.[0]);
  return (
    <div className="backup-manual">
      {error ? (
        <Alert
          type="error"
          showIcon
          message="目标加载失败"
          description={error}
          action={
            <Button size="small" onClick={onRefresh}>
              重试
            </Button>
          }
        />
      ) : targets === null ? (
        <div className="backup-loading" role="status">
          <Spin size="small" /> 正在加载目标…
        </div>
      ) : !targets.length ? (
        <div className="backup-empty">
          <CloudServerOutlined />
          <h2>尚未接入虚拟化渠道</h2>
          <p>在主机详情的「采集渠道」中启用 Proxmox VE 或 vSphere，即可检查这台主机的备份。</p>
          <Link to="/hosts">前往主机管理 →</Link>
        </div>
      ) : (
        <>
          <div className="backup-target">
            <label htmlFor="backup-target">探测目标</label>
            <Select
              id="backup-target"
              value={active ? targetKey(active) : undefined}
              placeholder="选择虚拟化主机"
              showSearch
              optionFilterProp="label"
              onChange={onSelect}
              options={targets.map((item) => ({
                value: targetKey(item),
                label: `${item.hostname || item.host_uuid} · ${platforms[item.platform]}`,
              }))}
            />
          </div>
          {active ? (
            <TargetProbe key={targetKey(active)} target={active} />
          ) : (
            <Alert type="info" showIcon message="先前选择的渠道已不可用，请重新选择探测目标。" />
          )}
        </>
      )}
    </div>
  );
}

function targetLabel(target) {
  return `${target.hostname || target.host_uuid} · ${platforms[target.platform]}`;
}

function ReportCounts({ counts }) {
  return (
    <span className="backup-count-labels">
      {Object.entries(states).filter(([key]) => counts?.[key] > 0).map(([key, state]) => (
        <Tag key={key} color={state.color}>{state.label} {counts[key]}</Tag>
      ))}
    </span>
  );
}

function reportCounts(items) {
  const counts = { fresh: 0, stale: 0, missing: 0, unknown: 0 };
  items.forEach(({ status }) => { counts[Object.hasOwn(states, status) ? status : 'unknown']++; });
  return counts;
}

function PolicyEditor({ existing, targets, onCancel, onSave }) {
  const [form] = Form.useForm();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [channels, setChannels] = useState(null);
  const [channelError, setChannelError] = useState('');
  const alertsEnabled = Form.useWatch('alert_enabled', form);
  const options = targets.map((target) => ({ value: targetKey(target), label: targetLabel(target) }));
  if (existing && !options.some((option) => option.value === targetKey(existing))) {
    options.push({ value: targetKey(existing), label: targetLabel(existing), disabled: true });
  }
  const channelOptions = (channels || []).filter((item) => item.enabled)
    .map((item) => ({ value: String(item.id), label: item.name }));
  const channelID = String(existing?.notify_instance_id || '');
  if (channelID && !channelOptions.some((option) => option.value === channelID)) {
    channelOptions.push({ value: channelID, label: `通知渠道 #${channelID}${channels ? ' · 不可用' : ''}`, disabled: true });
  }

  useEffect(() => {
    if (!alertsEnabled || channels !== null || channelError) return;
    const controller = new AbortController();
    client.request('GET', '/plugins/instances', { signal: controller.signal })
      .then((rows) => {
        if (!controller.signal.aborted) setChannels(Array.isArray(rows) ? rows : []);
      })
      .catch((err) => {
        if (!controller.signal.aborted) setChannelError(errorMessage(err, '无法加载通知渠道'));
      });
    return () => controller.abort();
  }, [alertsEnabled, channels, channelError]);

  const save = async (values) => {
    const target = targets.find((item) => targetKey(item) === values.target);
    if (!existing && !target) {
      setError('所选渠道已不可用，请重新选择。');
      return;
    }
    setSaving(true);
    setError('');
    try {
      const payload = {
        name: values.name.trim(),
        max_age_hours: values.max_age_hours,
        alert_enabled: values.alert_enabled,
      };
      const previousChannel = existing?.notify_instance_id ?? null;
      if (values.alert_enabled) {
        const selectedChannel = values.notify_instance_id ? Number(values.notify_instance_id) : null;
        if (selectedChannel !== previousChannel) payload.notify_instance_id = selectedChannel;
      }
      const policy = existing
        ? await client.put()(`/backup-policies/${existing.id}`, payload)
        : await client.post()('/backup-policies', { ...payload, host_uuid: target.host_uuid, platform: target.platform });
      onSave(policy);
    } catch (err) {
      setError(errorMessage(err, '无法保存备份策略，请重试。'));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal open title={existing ? '编辑备份策略' : '新建备份策略'} onOk={form.submit} onCancel={onCancel}
      confirmLoading={saving} okText="保存" cancelText="取消" maskClosable={!saving} closable={!saving}
      keyboard={!saving} cancelButtonProps={{ disabled: saving }}>
      {error && <Alert showIcon type="error" message={error} className="backup-form-alert" />}
      <Form form={form} layout="vertical" disabled={saving} onFinish={save} initialValues={{
        name: existing?.name,
        target: existing ? targetKey(existing) : targets.length === 1 ? targetKey(targets[0]) : undefined,
        max_age_hours: existing?.max_age_hours ?? 24,
        alert_enabled: Boolean(existing?.alert_enabled),
        notify_instance_id: channelID,
      }}>
        <Form.Item name="name" label="策略名称" rules={[{ required: true, whitespace: true, message: '请输入策略名称' }]}>
          <Input maxLength={128} placeholder="例如 生产虚拟机每日备份" />
        </Form.Item>
        <Form.Item name="target" label="探测目标" rules={[{ required: true, message: '请选择虚拟化渠道' }]}>
          <Select showSearch disabled={Boolean(existing)} optionFilterProp="label" options={options} placeholder="选择虚拟化主机" />
        </Form.Item>
        <Form.Item name="max_age_hours" label="备份时限（小时）"
          extra={existing ? '时限变更后，下次运行将重新判断告警。' : undefined} rules={[
          { required: true, type: 'integer', min: 1, max: 8760, message: '请输入 1 至 8760 小时的整数' },
        ]}>
          <InputNumber min={1} max={8760} precision={0} style={{ width: '100%' }} />
        </Form.Item>
        <Form.Item name="alert_enabled" label="备份异常与恢复通知" valuePropName="checked"
          extra="开启后，定时检查发现备份超时、缺失或恢复时会发送通知。">
          <Switch aria-label="备份异常与恢复通知" />
        </Form.Item>
        {alertsEnabled && (
          <Form.Item name="notify_instance_id" label="通知渠道"
            extra={channelError || (channels && !channels.some((item) => item.enabled) ? '请在插件中心添加并启用通知渠道。' : undefined)}>
            <Select loading={channels === null && !channelError}
              options={[{ value: '', label: '所有已启用渠道' }, ...channelOptions]} />
          </Form.Item>
        )}
      </Form>
    </Modal>
  );
}

function PolicyHistory({ policy, target, onClose, revision, checking, focusRunId }) {
  const [history, setHistory] = useState(null);
  const [error, setError] = useState('');
  const [selected, setSelected] = useState(focusRunId);
  const [attempt, setAttempt] = useState(0);
  const section = useRef(null);
  useEffect(() => { section.current?.scrollIntoView({ block: 'nearest' }); }, []);
  useEffect(() => {
    const controller = new AbortController();
    setError('');
    client.request('GET', `/backup-policies/${policy.id}/history`, { signal: controller.signal })
      .then((rows) => {
        if (!controller.signal.aborted) setHistory(Array.isArray(rows) ? rows : []);
      })
      .catch((err) => {
        if (!controller.signal.aborted) setError(errorMessage(err, '无法加载备份探测历史'));
      });
    return () => controller.abort();
  }, [policy.id, revision, attempt]);
  const entry = history?.find((row) => row.id === selected) || history?.[0];

  return (
    <section ref={section} className="backup-policy-history" aria-label="备份历史">
      <header className="backup-section-title">
        <div><h2>{policy.name} · 备份历史</h2><p>{targetLabel(target)}</p></div>
        <Button size="small" onClick={onClose}>收起历史</Button>
      </header>
      {checking && <div className="backup-loading" role="status"><Spin size="small" /> 正在按策略检查备份…</div>}
      {error ? (
        <Alert showIcon type="error" message={error} action={<Button size="small" onClick={() => setAttempt((n) => n + 1)}>重试</Button>} />
      ) : history === null ? (
        <div className="backup-loading" role="status"><Spin size="small" /> 正在加载历史…</div>
      ) : !entry ? (
        !checking && <p>暂无运行记录。点击「立即检查」，或等待定时任务运行。</p>
      ) : (
        <>
          <div className="backup-history-picker">
            <label htmlFor="backup-history-entry">选择运行记录</label>
            <Select id="backup-history-entry" value={entry.id} onChange={setSelected} options={history.map((row) => {
              const trigger = { manual: '手动', scheduled: '定时' }[row.trigger];
              return {
                value: row.id,
                label: [localTime(row.checked_at), trigger, row.status === 'success' ? '已读取证据' : '检查失败']
                  .filter(Boolean).join(' · '),
              };
            })} />
          </div>
          {entry.status === 'success' && Array.isArray(entry.report?.items) ? (
            <EvidenceReport key={entry.id} report={entry.report} target={target} />
          ) : (
            <Alert type="warning" showIcon message="该次检查未完成" description={entry.error} />
          )}
        </>
      )}
    </section>
  );
}

function BackupPolicies({ targets, targetError, refreshTargets, selected, onSelect }) {
  const [policies, setPolicies] = useState(null);
  const [jobs, setJobs] = useState(null);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  const [editor, setEditor] = useState(null);
  const [deleting, setDeleting] = useState(null);
  const [checking, setChecking] = useState(null);
  const [lastManualRun, setLastManualRun] = useState(null);
  const checkRequest = useRef(null);
  const [notice, noticeHolder] = message.useMessage();
  const refresh = () => setRevision((n) => n + 1);
  const policy = policies?.find((item) => String(item.id) === selected);
  const findTarget = (item) => targets?.find((target) => targetKey(target) === targetKey(item)) || item;

  useEffect(() => () => checkRequest.current?.abort(), []);

  useEffect(() => {
    const controller = new AbortController();
    const config = { signal: controller.signal };
    setError('');
    client.request('GET', '/backup-policies', config)
      .then((rows) => {
        if (!controller.signal.aborted) setPolicies(Array.isArray(rows) ? rows : []);
      })
      .catch((err) => {
        if (!controller.signal.aborted) setError(errorMessage(err, '无法读取备份策略'));
      });
    client.request('GET', '/cron-jobs', config)
      .then((rows) => {
        if (!controller.signal.aborted) setJobs(Array.isArray(rows) ? rows : []);
      })
      .catch(() => {
        if (!controller.signal.aborted) setJobs(null);
      });
    return () => controller.abort();
  }, [revision]);

  const checkPolicy = async (item) => {
    if (checkRequest.current) return;
    const controller = new AbortController();
    checkRequest.current = controller;
    setChecking(item.id);
    onSelect(String(item.id));
    try {
      const run = await client.request('POST', `/backup-policies/${item.id}/run`, {
        timeout: 55000,
        signal: controller.signal,
      });
      if (controller.signal.aborted) return;
      setLastManualRun(run);
      refresh();
      if (run.status === 'success') {
        notice.success('备份检查完成，已保存记录');
      } else {
        notice.warning(run.error || '检查失败，已保存记录');
      }
    } catch (err) {
      if (controller.signal.aborted) return;
      notice.error(errorMessage(err, '未能确认本次检查结果，请先查看历史。'));
      refresh();
    } finally {
      checkRequest.current = null;
      if (!controller.signal.aborted) setChecking(null);
    }
  };

  const deletePolicy = async (item) => {
    setDeleting(item.id);
    try {
      await client.delete()(`/backup-policies/${item.id}`);
      if (policy?.id === item.id) onSelect('');
      setPolicies((list) => list.filter(({ id }) => id !== item.id));
      refresh();
      notice.success('策略已删除');
    } catch (err) {
      notice.error(errorMessage(err, '无法删除备份策略'));
    } finally {
      setDeleting(null);
    }
  };

  return (
    <div className="backup-policies">
      {noticeHolder}
      <div className="backup-policy-toolbar">
        <Button icon={<ReloadOutlined />} onClick={() => { refresh(); refreshTargets(); }}>刷新</Button>
        <Button type="primary" icon={<PlusOutlined />} disabled={!targets?.length} onClick={() => setEditor({})}>新建策略</Button>
      </div>
      {targetError && <Alert type="warning" showIcon message={targetError} />}
      {error && <Alert showIcon type="error" message={error} />}
      {policies === null && !error && <div className="backup-loading" role="status"><Spin size="small" /> 正在加载策略…</div>}
      {policies?.length === 0 && (
        <div className="backup-empty">
          <CloudServerOutlined />
          <h2>还没有备份策略</h2>
          {targets?.length ? (
            <p>保存目标与备份时限后，可立即检查或设置定时任务。</p>
          ) : (
            <p>请先在 <Link to="/hosts">主机管理</Link> 中启用 Proxmox VE 或 vSphere 采集渠道。</p>
          )}
        </div>
      )}
      {policies?.length > 0 && (
        <div className="backup-policy-list">
          {policies.map((item) => {
            const linked = jobs?.filter((job) => job.target_type === 'backup' && job.target_id === item.id);
            const schedules = linked?.filter((job) => job.enabled).length || 0;
            const shown = policy?.id === item.id;
            return (
              <article className="backup-policy" key={item.id} aria-label={item.name} data-selected={shown}>
                <div className="backup-policy-identity">
                  <strong>{item.name}</strong>
                  <small>{targetLabel(findTarget(item))} · {item.max_age_hours} 小时</small>
                </div>
                <div className="backup-policy-check">
                  <small>{item.last_checked_at ? localTime(item.last_checked_at) : '还没有运行'}</small>
                  {item.last_status === 'success' && (
                    !Object.values(item.last_counts || {}).some((n) => n > 0)
                      ? <Tag>没有可见对象</Tag>
                      : <ReportCounts counts={item.last_counts} />
                  )}
                  {item.last_status === 'error' && <Tag color="warning" title={item.last_error}>检查失败</Tag>}
                </div>
                <div className="backup-policy-schedule">
                  {linked && <Tag color={schedules ? 'processing' : 'default'}>
                    {schedules ? `运行计划 ${schedules} 项` : linked.length ? '计划已暂停' : '待设置计划'}
                  </Tag>}
                  <Tag color={item.alert_enabled ? 'processing' : 'default'}>{item.alert_enabled ? '通知已开启' : '通知已关闭'}</Tag>
                </div>
                <div className="backup-policy-actions">
                  <Button type="link" size="small" icon={<PlayCircleOutlined />}
                    title="按已保存的策略检查并记录结果，告警由定时检查更新"
                    loading={checking === item.id} disabled={checking !== null || deleting === item.id}
                    onClick={() => checkPolicy(item)}>立即检查</Button>
                  <Link to={`/cron-jobs?target_type=backup&target_id=${item.id}`}>{linked?.length ? '管理计划' : '设置计划'}</Link>
                  <Button type="link" size="small" onClick={() => onSelect(shown ? '' : String(item.id))}
                    aria-expanded={shown}>历史</Button>
                  <Button type="link" size="small" disabled={checking === item.id}
                    onClick={() => setEditor({ existing: item })}>编辑</Button>
                  <Popconfirm title={`删除策略「${item.name}」？`} description="策略的运行记录也将删除。"
                    disabled={checking === item.id}
                    onConfirm={() => deletePolicy(item)} okText="删除" cancelText="取消">
                    <Button type="link" size="small" danger disabled={checking === item.id} loading={deleting === item.id}>删除</Button>
                  </Popconfirm>
                </div>
              </article>
            );
          })}
        </div>
      )}
      {selected && !policy && policies && <Alert showIcon type="info" message="该备份策略已不可用" />}
      {policy && (
        <PolicyHistory key={`${policy.id}:${lastManualRun?.policy_id === policy.id ? lastManualRun.id : ''}`}
          policy={policy} target={findTarget(policy)} revision={revision} checking={checking === policy.id}
          focusRunId={lastManualRun?.policy_id === policy.id ? lastManualRun.id : undefined}
          onClose={() => onSelect('')} />
      )}
      {editor && (
        <PolicyEditor existing={editor.existing} targets={targets || []} onCancel={() => setEditor(null)} onSave={(saved) => {
          setEditor(null);
          setPolicies((list) => list?.some(({ id }) => id === saved.id)
            ? list.map((item) => item.id === saved.id ? { ...item, ...saved } : item)
            : [saved, ...(list || [])]);
          onSelect(String(saved.id));
          refresh();
          notice.success(editor.existing ? '策略已更新' : '策略已创建');
        }} />
      )}
    </div>
  );
}

function BackupWorkspace() {
  const [targets, setTargets] = useState(null);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  const [params, setParams] = useSearchParams();
  const refreshTargets = () => setRevision((n) => n + 1);
  const selectedTarget = params.get('target');
  const activeTab = selectedTarget || params.get('tab') === 'manual' ? 'manual' : 'policy';
  useEffect(() => {
    const controller = new AbortController();
    setError('');
    client.request('GET', '/backup-targets', { signal: controller.signal })
      .then((rows) => {
        if (!controller.signal.aborted) setTargets(Array.isArray(rows) ? rows : []);
      })
      .catch((err) => {
        if (!controller.signal.aborted) setError(errorMessage(err, '无法读取已接入的备份探测目标。'));
      });
    return () => controller.abort();
  }, [revision]);
  return (
    <section className="backup-page" aria-labelledby="backup-page-title">
      <header className="backup-heading">
        <div className="backup-heading-icon"><DatabaseOutlined /></div>
        <div>
          <h1 id="backup-page-title">备份探测</h1>
          <p>检查虚拟机和容器的备份时效，追踪超时和缺少记录的对象。</p>
        </div>
      </header>
      <Tabs activeKey={activeTab} onChange={(tab) => setParams(tab === 'manual' ? { tab } : {}, { replace: true })}
        destroyInactiveTabPane items={[
          { key: 'policy', label: '策略与历史', children: (
            <BackupPolicies targets={targets} targetError={error} refreshTargets={refreshTargets} selected={params.get('policy')}
              onSelect={(id) => setParams(id ? { policy: id } : {}, { replace: true })} />
          ) },
          { key: 'manual', label: '手动探测', children: (
            <ManualProbe targets={targets} error={error} selected={selectedTarget}
              onSelect={(target) => setParams({ target }, { replace: true })}
              onRefresh={refreshTargets} />
          ) },
        ]} />
    </section>
  );
}

export default function BackupProbes() {
  const tenant = useAuthStore((state) => state.tenant?.id);
  return <BackupWorkspace key={tenant} />;
}
