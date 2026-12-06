import React, { useEffect, useState } from 'react';
import { Alert, Button, Space, Table, Tag, Typography } from 'antd';
import client from '../api/client';

export default function ProbeDiagnostics() {
  const [data, setData] = useState(null);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setError('');
    client.request('GET', '/plugins/probe-diagnostics', { signal: controller.signal })
      .then((report) => { if (!controller.signal.aborted) setData(report); })
      .catch((err) => {
        if (!controller.signal.aborted) setError(err.response?.data?.error || '无法加载探测目录诊断');
      });
    return () => controller.abort();
  }, [revision]);

  const manifests = data?.manifests ?? [];
  const nodes = data?.nodes ?? [];
  const shortDigest = (digest) => digest ? <Typography.Text code title={digest}>{digest.slice(0, 12)}</Typography.Text> : '—';
  return <Space direction="vertical" size={12} style={{ display: 'flex' }}>
    <Button onClick={() => setRevision((value) => value + 1)}>刷新诊断</Button>
    {error && <Alert type="error" showIcon message={error} />}
    {!error && nodes.some((node) => node.digest && node.digest !== data?.digest) &&
      <Alert type="warning" showIcon message="节点加载的探测目录不同"
        description="同步各节点的探测清单和后端版本后，重新检查目录指纹。" />}
    <Table size="small" rowKey="address" aria-label="节点目录版本" dataSource={nodes}
      loading={!data && !error} pagination={false} scroll={{ x: 450 }}
      columns={[
        { title: '节点', dataIndex: 'address', render: (address, row) => row.local ? `${address || '本机'}（当前节点）` : address },
        { title: '目录指纹', dataIndex: 'digest', render: shortDigest },
        { title: '状态', key: 'status', render: (_, row) => {
          if (row.local) return <Tag>当前节点</Tag>;
          if (!row.digest) return <Tag>暂无数据</Tag>;
          return row.digest === data?.digest ? <Tag color="green">一致</Tag> : <Tag color="orange">有差异</Tag>;
        } },
      ]} />
    <Table size="small" rowKey={(entry) => `${entry.source}/${entry.file}`} aria-label="探测清单加载结果"
      dataSource={manifests} loading={!data && !error} scroll={{ x: 675 }} pagination={{ pageSize: 10, hideOnSinglePage: true }}
      columns={[
        { title: '清单', dataIndex: 'file', render: (file) => file || '目录' },
        { title: '来源', dataIndex: 'source', render: (source) => source === 'builtin' ? '内置' : '自定义' },
        { title: '插件', dataIndex: 'id', render: (id, row) => id ? `${id} · v${row.version}` : '—' },
        { title: '加载结果', dataIndex: 'error', render: (reason) => reason
          ? <><Tag color="red">失败</Tag><span>{reason}</span></> : <Tag color="green">已加载</Tag> },
      ]} />
  </Space>;
}
