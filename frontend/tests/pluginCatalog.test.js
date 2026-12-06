import assert from 'node:assert/strict';
import { test } from 'node:test';
import { configDefaults, filterPlugins, pluginConfig, probeMeta, probeOptions } from '../src/utils/pluginCatalog.js';

const http = { id: 'probe-http', probe_type: 'http', type: 'probe', name: 'HTTP' };
const blackbox = {
  id: 'probe-blackbox', probe_type: 'blackbox', type: 'probe', name: 'Blackbox Exporter',
  description: '复用 Prometheus 模块', config_fields: [
    { key: 'exporter_url' }, { key: 'module', default: 'http_2xx' },
  ],
};
const types = [http, blackbox];

test('catalog search combines category, identifiers, translated labels and case-insensitive terms', () => {
  assert.deepEqual(filterPlugins(types, 'all', 'blackBOX  模块'), [blackbox]);
  assert.deepEqual(filterPlugins(types, 'collector', 'blackbox'), []);
  assert.deepEqual(filterPlugins(types, 'probe', '可用性'), types);
});

test('registered probe types are selectable and legacy HTTPS edits resolve to the HTTP schema', () => {
  assert.deepEqual(probeOptions(types).map(({ value }) => value), ['http', 'https', 'blackbox']);
  assert.equal(probeMeta(types, 'https'), http);
  assert.equal(probeMeta(types, 'unknown'), undefined);
});

test('plugin config preserves custom module names and excludes fields from earlier selections', () => {
  assert.deepEqual(configDefaults(blackbox), { module: 'http_2xx' });
  assert.deepEqual(pluginConfig(blackbox, { exporter_url: 'http://exporter/probe', module: 'custom_tcp', password: 'old' }),
    { exporter_url: 'http://exporter/probe', module: 'custom_tcp' });
  assert.deepEqual(pluginConfig(http, { module: 'http_2xx' }), {});
  // PUT merges config by key; sending an explicitly cleared optional field removes its stored value.
  assert.deepEqual(pluginConfig({ config_fields: [{ key: 'keyword' }] }, { keyword: '' }), { keyword: '' });
});
