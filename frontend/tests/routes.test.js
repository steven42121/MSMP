import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import vm from 'node:vm';
import { transformWithEsbuild } from 'vite';
import { createRoutesFromChildren, matchRoutes } from 'react-router-dom';
import * as navigation from '../src/utils/navigation.js';

const require = createRequire(import.meta.url);

// Build App's actual JSX without mounting a browser. React Router validates the
// resulting route tree, including the shape of nested lazy-loaded routes.
test('login, protected details, and unknown URLs form a valid React Router tree', async () => {
  const source = await readFile(new URL('../src/App.jsx', import.meta.url), 'utf8');
  const { code } = await transformWithEsbuild(source, 'App.jsx', { loader: 'jsx', format: 'cjs' });
  const module = { exports: {} };
  const stub = () => null;
  const requireApp = (specifier) => {
    if (specifier === './utils/navigation') return navigation;
    if (specifier === './store/auth') return { useAuthStore: () => null };
    if (specifier === './hooks/useGlobalMouseTracker') return { useGlobalMouseTracker: () => {} };
    if (specifier.startsWith('./')) return { __esModule: true, default: stub };
    if (specifier === 'antd') return { Result: stub, Button: stub };
    return require(specifier);
  };
  vm.runInNewContext(code, { module, exports: module.exports, require: requireApp });
  const app = module.exports.default();
  const routes = createRoutesFromChildren(app.props.children.props.children);
  const leaf = (path) => matchRoutes(routes, path).at(-1).route;
  assert.equal(leaf('/login').path, '/login');
  assert.equal(leaf('/dashboard').path, 'dashboard');
  assert.equal(leaf('/hosts/node-1/assets').path, 'hosts/:uuid/assets');
  assert.equal(leaf('/tasks/42').path, 'tasks/:id');
  assert.equal(leaf('/unknown').path, '*');
  for (const { path } of navigation.pageRoutes) {
    assert.equal(leaf(path).path, path.slice(1));
  }
});
