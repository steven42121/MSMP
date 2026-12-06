import assert from 'node:assert/strict';
import test from 'node:test';
import { loginErrorMessage, loginReturnTo } from '../src/utils/login.js';

test('login restores an internal detail page with query and hash', () => {
  assert.equal(loginReturnTo({ pathname: '/hosts/abc', search: '?tab=metrics', hash: '#cpu' }), '/hosts/abc?tab=metrics#cpu');
});

test('login rejects external destinations, malformed locations and login loops', () => {
  for (const from of [undefined, {}, { pathname: 'https://external.example' }, { pathname: '//external.example' }, { pathname: '/\\external.example' }, { pathname: '/login' }]) {
    assert.equal(loginReturnTo(from), '/dashboard');
  }
});

test('login explains credential, rate-limit and connectivity failures', () => {
  assert.match(loginErrorMessage({ response: { status: 401 } }), /用户名或密码错误/);
  assert.equal(loginErrorMessage({ response: { status: 429, data: { error: '登录尝试次数过多，请稍后再试' } } }), '登录尝试次数过多，请稍后再试');
  assert.match(loginErrorMessage({ code: 'ERR_NETWORK' }), /无法连接服务器/);
  assert.equal(loginErrorMessage({ code: 'ERR_BACKEND_UNAVAILABLE', message: '所有后端节点暂时不可用，请稍后重试' }), '所有后端节点暂时不可用，请稍后重试');
});
