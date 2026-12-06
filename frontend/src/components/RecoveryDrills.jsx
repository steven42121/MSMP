import React, { useEffect, useState } from 'react';
import { Alert, Button, Form, Input, Modal, Select, Table, Tag } from 'antd';
import client from '../api/client';

export function RecoveryDrillStatus({ drill }) {
  if (!drill) return <Tag>恢复未演练</Tag>;
  return drill.result === 'passed'
    ? <Tag color="green">恢复已验证</Tag>
    : <Tag color="red">恢复演练失败</Tag>;
}

export default function RecoveryDrills({ policyID, revision, onSaved, formatTime }) {
  const [form] = Form.useForm();
  const [rows, setRows] = useState(null);
  const [error, setError] = useState('');
  const [editError, setEditError] = useState('');
  const [open, setOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    setError('');
    client.request('GET', `/backup-policies/${policyID}/drills`, { signal: controller.signal })
      .then((records) => { if (!controller.signal.aborted) setRows(records); })
      .catch((err) => {
        if (!controller.signal.aborted) setError(err.response?.data?.error || '无法加载恢复演练记录');
      });
    return () => controller.abort();
  }, [policyID, revision, retry]);

  async function save(values) {
    setSaving(true);
    setEditError('');
    try {
      await client.post()(`/backup-policies/${policyID}/drills`, {
        ...values, performed_at: new Date(values.performed_at).toISOString(),
      });
      setOpen(false);
      onSaved();
    } catch (err) {
      setEditError(err.response?.data?.error || '无法保存恢复演练记录');
    } finally { setSaving(false); }
  }

  return <section className="backup-policy-history" aria-label="恢复演练">
    <header className="backup-section-title">
      <div><h2>恢复演练</h2><p>记录在虚拟化平台完成的恢复演练及结果。</p></div>
      <Button onClick={() => { form.resetFields(); setEditError(''); setOpen(true); }}>记录演练</Button>
    </header>
    {error ? <Alert showIcon type="error" message={error}
      action={<Button size="small" onClick={() => setRetry((value) => value + 1)}>重试</Button>} /> : (
      <Table size="small" rowKey="id" loading={rows === null} dataSource={rows || []}
        pagination={{ pageSize: 5, hideOnSinglePage: true, showSizeChanger: false }}
        locale={{ emptyText: '暂无恢复演练记录' }}
        columns={[
          { title: '演练时间', dataIndex: 'performed_at', render: formatTime },
          { title: '结果', key: 'result', render: (_, row) => <RecoveryDrillStatus drill={row} /> },
          { title: '证据', dataIndex: 'evidence', render: (text) => <span style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{text}</span> },
        ]} />
    )}
    <Modal open={open} title="记录恢复演练" onCancel={() => setOpen(false)} onOk={form.submit} okText="保存"
      confirmLoading={saving} closable={!saving} cancelButtonProps={{ disabled: saving }} maskClosable={!saving}>
      {editError && <Alert type="error" showIcon message={editError} />}
      <Form form={form} layout="vertical" onFinish={save}>
        <Form.Item label="演练时间（本地时间）" name="performed_at" rules={[
          { required: true, message: '请选择演练时间' },
          { validator: (_, value) => !value || new Date(value).getTime() <= Date.now()
            ? Promise.resolve() : Promise.reject(new Error('演练时间不能晚于当前时间')) },
        ]}><Input type="datetime-local" /></Form.Item>
        <Form.Item label="演练结果" name="result" rules={[{ required: true, message: '请选择演练结果' }]}>
          <Select options={[{ value: 'passed', label: '通过' }, { value: 'failed', label: '失败' }]} />
        </Form.Item>
        <Form.Item label="演练证据" name="evidence" rules={[{ required: true, whitespace: true, message: '请填写演练证据' }]}>
          <Input.TextArea rows={4} maxLength={2000} placeholder="例如：恢复的对象、验证步骤、工单编号或失败原因" />
        </Form.Item>
      </Form>
    </Modal>
  </section>;
}
