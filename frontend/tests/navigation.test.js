import test from 'node:test';
import assert from 'node:assert/strict';
import { getPageNavigation, getVisibleNavigation, pageRoutes } from '../src/utils/navigation.js';

test('host, asset, and task details keep their parent menu and specific title', () => {
  assert.deepEqual(getPageNavigation('/hosts/node-1'), { label: '主机详情', menuKey: '/hosts' });
  assert.deepEqual(getPageNavigation('/hosts/node-1/assets'), { label: '资产清单', menuKey: '/hosts' });
  assert.deepEqual(getPageNavigation('/tasks/42/'), { label: '任务详情', menuKey: '/tasks' });
  assert.deepEqual(getPageNavigation('/llm-config'), { label: 'LLM 智能配置', menuKey: '/settings' });
  assert.equal(getPageNavigation('/hosts/node-1/unknown').menuKey, null);
});

test('members see accessible pages, including their own account settings', () => {
  const keys = getVisibleNavigation({ role: 'member' }).map(({ path }) => path);
  assert.ok(keys.includes('/dashboard'));
  assert.ok(keys.includes('/settings'));
  assert.ok(keys.includes('/probes'));
  for (const path of ['/alert-rules', '/agent-tokens', '/cron-jobs', '/backup-probes', '/plugins', '/cluster-nodes', '/security', '/tenants', '/users', '/audit-logs']) {
    assert.ok(!keys.includes(path), path);
    assert.equal(pageRoutes.find((route) => route.path === path)?.adminOnly, true, path);
  }
  assert.equal(pageRoutes.find((route) => route.path === '/llm-config')?.adminOnly, true);
});

test('administrators see management menus but no detail-page placeholders', () => {
  const keys = getVisibleNavigation({ role: 'admin' }).map(({ path }) => path);
  assert.ok(keys.includes('/users'));
  assert.ok(keys.includes('/security'));
  assert.ok(keys.includes('/cluster-nodes'));
  assert.ok(keys.includes('/backup-probes'));
  assert.ok(keys.every((key) => !key.includes(':')));
  assert.equal(new Set(pageRoutes.map(({ path }) => path)).size, pageRoutes.length);
  assert.deepEqual(getVisibleNavigation(null), getVisibleNavigation({ role: 'member' }));
});
