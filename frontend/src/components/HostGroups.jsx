import React, { useEffect, useState } from 'react';
import { Alert, Button, Input, List, Modal, Popconfirm, Select, Space, message } from 'antd';
import { useSearchParams } from 'react-router-dom';
import client from '../api/client';
import { useAuthStore } from '../store/auth';

export function useHostGroups() {
  const tenant = useAuthStore((state) => state.tenant?.id);
  const [groups, setGroups] = useState([]);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    client.request('GET', '/host-groups', { signal: controller.signal }).then((rows) => {
      if (controller.signal.aborted) return;
      setGroups(rows);
      setError('');
    }).catch(() => {
      if (!controller.signal.aborted) {
        setGroups([]);
        setError('分组加载失败');
      }
    });
    return () => controller.abort();
  }, [tenant, revision]);
  return { groups, error, refresh: () => setRevision((value) => value + 1) };
}

export function useHostGroupFilter() {
  const [params, setParams] = useSearchParams();
  return [params.get('group_id') || '', (value) => {
    const next = new URLSearchParams(params);
    if (value) next.set('group_id', value);
    else next.delete('group_id');
    setParams(next);
  }];
}

export function withHostGroup(path, group) {
  if (!group) return path;
  const [pathname, search] = path.split('?');
  const params = new URLSearchParams(search);
  params.set('group_id', group);
  return `${pathname}?${params}`;
}

const groupOptions = (groups) => groups.map(({ id, name }) => ({ value: String(id), label: name }));

export function HostGroupFilter({ groups, error, value, onChange }) {
  const options = [{ value: 'ungrouped', label: '未分组' }, ...groupOptions(groups)];
  if (value && !options.some((option) => option.value === value)) {
    options.push({ value, label: error || '分组不可用', disabled: true });
  }
  return <Select aria-label="主机分组" placeholder={error || '全部分组'} allowClear showSearch
    optionFilterProp="label" style={{ minWidth: 145, maxWidth: 225 }} value={value || undefined}
    onChange={onChange} options={options} />;
}

export function HostGroupManager({ groups, onChange, onClose, onDelete }) {
  const [editing, setEditing] = useState(null);
  const [name, setName] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [notice, holder] = message.useMessage();
  const edit = (group) => { setEditing(group); setName(group.name); setError(''); };
  const save = async () => {
    if (busy || !name.trim()) return;
    setBusy(true);
    setError('');
    try {
      if (editing) await client.put()(`/host-groups/${editing.id}`, { name });
      else await client.post()('/host-groups', { name });
      setEditing(null);
      setName('');
      onChange();
    } catch (err) {
      setError(err.response?.data?.error || '无法保存主机分组');
    } finally { setBusy(false); }
  };
  const remove = async (group) => {
    setBusy(true);
    try {
      await client.delete()(`/host-groups/${group.id}`);
      if (editing?.id === group.id) { setEditing(null); setName(''); }
      onDelete(group.id);
      onChange();
    } catch (err) {
      notice.error(err.response?.data?.error || '无法删除主机分组');
    } finally { setBusy(false); }
  };
  return <Modal open title="管理主机分组" footer={null} onCancel={onClose}>
    {holder}
    <Space direction="vertical" style={{ width: '100%' }}>
      <Space wrap>
        <Input aria-label="分组名称" placeholder="例如：生产环境" value={name} maxLength={80}
          onChange={(event) => setName(event.target.value)} onPressEnter={save} />
        <Button type="primary" loading={busy} disabled={!name.trim()} onClick={save}>{editing ? '保存名称' : '新建分组'}</Button>
        {editing && <Button onClick={() => { setEditing(null); setName(''); setError(''); }}>取消编辑</Button>}
      </Space>
      {error && <Alert type="error" showIcon message={error} />}
      <List dataSource={groups} locale={{ emptyText: '暂无分组' }} renderItem={(group) => (
        <List.Item actions={[
          <Button key="edit" type="link" disabled={busy} onClick={() => edit(group)}>编辑</Button>,
          <Popconfirm key="delete" title="删除分组？" description="分组内主机将移到「未分组」。"
            onConfirm={() => remove(group)}>
            <Button type="link" danger disabled={busy}>删除</Button>
          </Popconfirm>,
        ]}><span>{group.name}</span></List.Item>
      )} />
    </Space>
  </Modal>;
}

export function HostGroupAssignment({ groups, hostIDs, onClose, onSave }) {
  const [group, setGroup] = useState();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  async function assign() {
    setBusy(true);
    setError('');
    try {
      await client.put()('/host-groups/assign', { host_ids: hostIDs, group_id: group === 'ungrouped' ? null : Number(group) });
      onSave();
    } catch (err) {
      setError(err.response?.data?.error || '无法移动主机');
    } finally { setBusy(false); }
  }
  return <Modal open title={`移动 ${hostIDs.length} 台主机`} onCancel={onClose} onOk={assign}
    okText="移动" confirmLoading={busy} okButtonProps={{ disabled: !group }}>
    <Space direction="vertical" style={{ width: '100%' }}>
      <Select aria-label="目标分组" placeholder="选择目标分组" style={{ width: '100%' }}
        options={[{ value: 'ungrouped', label: '移到未分组' }, ...groupOptions(groups)]} value={group} onChange={setGroup} />
      {error && <Alert type="error" showIcon message={error} />}
    </Space>
  </Modal>;
}
