import React from 'react';
import { Form, Input, Select } from 'antd';

export default function PluginConfigFields({ meta }) {
  return (meta?.config_fields ?? []).map((field) => {
    let control = <Input />;
    let hint;
    if (field.secret || field.type === 'secret') {
      control = <Input.Password autoComplete="new-password" />;
    } else if (field.type === 'number') {
      control = <Input type="number" />;
    } else if (field.type === 'bool') {
      control = <Select options={[{ value: 'true', label: '是' }, { value: 'false', label: '否' }]} />;
    } else if (field.type === 'textarea') {
      control = <Input.TextArea rows={3} />;
    } else if (meta.driver === 'blackbox' && field.key === 'exporter_url') {
      control = <Input placeholder="https://exporter.example.com/probe" />;
      hint = '填写 MSMP 服务端可访问的 Blackbox Exporter 地址。';
    } else if (meta.driver === 'blackbox' && field.key === 'module') {
      control = <Input placeholder="http_2xx" />;
      hint = '使用该 Exporter 已配置的模块名，例如 http_2xx、tcp_connect 或自定义模块。';
    }

    return (
      <Form.Item
        key={`${meta.id}:${field.key}`}
        name={['config', field.key]} label={field.label} extra={hint}
        rules={field.required ? [{ required: true, whitespace: true, message: `请填写${field.label}` }] : []}
      >
        {control}
      </Form.Item>
    );
  });
}
