import assert from 'node:assert/strict';
import test from 'node:test';
import { ClusterClient, createAuthenticatedTransport } from '../src/api/clusterClient.js';

const nodeUrls = ['http://node-a', 'http://node-b', 'http://node-c'];
const networkError = () => Object.assign(new Error('connection reset'), { code: 'ECONNRESET' });
const httpError = status => Object.assign(new Error(`HTTP ${status}`), {
  response: { status, data: { error: 'backend detail' } },
});

test('reads fail over through each node and retain the final backend error', async () => {
  const calls = [];
  const finalError = httpError(503);
  const client = new ClusterClient(nodeUrls, {
    transport: async config => {
      calls.push(config.url);
      throw calls.length === 3 ? finalError : networkError();
    },
  });
  await assert.rejects(client.get()('/hosts'), error => error === finalError);
  assert.deepEqual(calls, nodeUrls.map(url => url + '/api/hosts'));
});

test('successful read failover returns server data', async () => {
  let calls = 0;
  const client = new ClusterClient(nodeUrls, {
    transport: async () => {
      if (++calls === 1) throw httpError(502);
      return { hosts: [1] };
    },
  });
  assert.deepEqual(await client.get()('/hosts'), { hosts: [1] });
  assert.equal(calls, 2);
});

for (const method of ['POST', 'PUT', 'PATCH', 'DELETE']) {
  for (const error of [networkError(), httpError(503)]) {
    test(`${method} never transparently repeats a failed write (${error.code || error.response.status})`, async () => {
      let calls = 0;
      const client = new ClusterClient(nodeUrls, { transport: async () => { calls++; throw error; } });
      await assert.rejects(client.request(method, '/tasks', { data: { command: 'restart' } }), actual => actual === error);
      assert.equal(calls, 1);
    });
  }
}

for (const status of [400, 401, 403, 404, 409, 422, 429, 500]) {
  test(`HTTP ${status} preserves application error and does not trip the circuit`, async () => {
    const error = httpError(status);
    let calls = 0;
    const client = new ClusterClient(nodeUrls, { transport: async () => { calls++; throw error; } });
    await assert.rejects(client.get()('/hosts'), actual => actual === error);
    assert.equal(calls, 1);
    assert.deepEqual(client.nodes.map(node => node.failures), [0, 0, 0]);
  });
}

test('cancelled requests are neither retried nor counted as node failures', async () => {
  const error = Object.assign(new Error('canceled'), { code: 'ERR_CANCELED', request: {} });
  let calls = 0;
  const client = new ClusterClient(nodeUrls, { transport: async () => { calls++; throw error; } });
  await assert.rejects(client.get()('/hosts'), actual => actual === error);
  assert.equal(calls, 1);
  assert.equal(client.nodes[0].failures, 0);
});

test('concurrent requests keep distinct complete attempt orders', async () => {
  const pending = [];
  const orders = { '/first': [], '/second': [] };
  const client = new ClusterClient(nodeUrls, {
    transport: (config, path) => {
      orders[path].push(config.url);
      return new Promise((resolve, reject) => pending.push({ resolve, reject }));
    },
  });
  const first = client.get()('/first');
  const second = client.get()('/second');
  // Interleave the two requests to catch use of a shared retry cursor.
  pending[0].reject(networkError());
  await Promise.resolve();
  pending[1].reject(networkError());
  await Promise.resolve();
  pending[2].reject(networkError());
  await Promise.resolve();
  pending[3].resolve('second');
  pending[4].resolve('first');
  assert.deepEqual(await Promise.all([first, second]), ['first', 'second']);
  assert.deepEqual(orders['/first'], nodeUrls.map(url => url + '/api/first'));
  assert.deepEqual(orders['/second'], [nodeUrls[1], nodeUrls[2]].map(url => url + '/api/second'));
});

test('a circuit opens after three failures and a successful cooldown retry resets it', async () => {
  let now = 1000;
  let calls = 0;
  const client = new ClusterClient([nodeUrls[0]], {
    now: () => now,
    transport: async () => { if (++calls <= 3) throw networkError(); return 'ok'; },
  });
  for (let i = 0; i < 3; i++) await assert.rejects(client.get()('/hosts'));
  await assert.rejects(client.get()('/hosts'), { code: 'ERR_BACKEND_UNAVAILABLE' });
  assert.equal(calls, 3);
  now += 60_000;
  assert.equal(await client.get()('/hosts'), 'ok');
  assert.equal(client.nodes[0].failures, 0);
  assert.equal(client.nodes[0].disabledUntil, 0);
  assert.equal(client.nodes[0].successCount, 1);
});

test('query parameter forms and DELETE request bodies remain intact', async () => {
  const calls = [];
  const client = new ClusterClient([nodeUrls[0]], { transport: async config => { calls.push(config); return {}; } });
  await client.get()('/hosts', { page_size: 100 });
  await client.get()('/hosts', { params: { page_size: 20 } });
  await client.delete()('/hosts', { data: { ids: [1, 2] } });
  await client.delete()('/snapshots', { snap_name: 'backup' });
  assert.deepEqual(calls[0].params, { page_size: 100 });
  assert.deepEqual(calls[1].params, { page_size: 20 });
  assert.deepEqual(calls[2].data, { ids: [1, 2] });
  assert.equal(calls[2].params, undefined);
  assert.deepEqual(calls[3].params, { snap_name: 'backup' });
});

test('node addresses are trimmed and duplicates are removed', () => {
  const client = new ClusterClient([' http://node-a/ ', 'http://node-a', '', 'http://node-b///']);
  assert.deepEqual(client.nodes.map(node => node.url), ['http://node-a', 'http://node-b']);
});

test('login failures do not clear an existing session or attach its credentials', async () => {
  let loggedOut = false;
  let request;
  const error = httpError(401);
  const transport = createAuthenticatedTransport({
    getAuth: () => ({ token: 'token-a', tenant: { id: 7 }, logout: () => { loggedOut = true; } }),
    transport: async config => { request = config; throw error; },
  });
  await assert.rejects(transport({ method: 'POST' }, '/auth/login'), actual => actual === error);
  assert.equal(loggedOut, false);
  assert.equal(request.headers.Authorization, undefined);
  assert.equal(request.headers['X-Tenant-Id'], undefined);
});

test('protected requests attach session headers and log out on HTTP 401', async () => {
  let loggedOut = false;
  let request;
  const transport = createAuthenticatedTransport({
    getAuth: () => ({ token: 'token-a', tenant: { id: 7 }, logout: () => { loggedOut = true; } }),
    transport: async config => { request = config; throw httpError(401); },
  });
  await assert.rejects(transport({ method: 'GET' }, '/hosts'));
  assert.equal(loggedOut, true);
  assert.equal(request.headers.Authorization, 'Bearer token-a');
  assert.equal(request.headers['X-Tenant-Id'], 7);
});

test('a stale HTTP 401 cannot sign out a newer session', async () => {
  let token = 'old-token';
  let loggedOut = false;
  const transport = createAuthenticatedTransport({
    getAuth: () => ({ token, logout: () => { loggedOut = true; } }),
    transport: async () => { token = 'new-token'; throw httpError(401); },
  });
  await assert.rejects(transport({ method: 'GET' }, '/hosts'));
  assert.equal(loggedOut, false);
});
