// Only reads can be replayed: a failed write may already have reached the server.
const readMethods = new Set(['GET', 'HEAD']);
const gatewayStatuses = new Set([502, 503, 504]);
const networkCodes = new Set([
  'ERR_NETWORK', 'ECONNABORTED', 'ETIMEDOUT', 'ECONNREFUSED',
  'ECONNRESET', 'EHOSTUNREACH', 'ENOTFOUND',
]);

function isNodeFailure(error) {
  if (error.code === 'ERR_CANCELED' || error.name === 'AbortError') return false;
  if (error.response) return gatewayStatuses.has(error.response.status);
  return networkCodes.has(error.code) || Boolean(error.request);
}

function normalizeParams(params) {
  if (params && typeof params === 'object' && !Array.isArray(params) && 'params' in params) {
    return params.params;
  }
  return params;
}

export class ClusterClient {
  constructor(urls, { transport, now = Date.now } = {}) {
    this.nodes = [...new Set(urls.map(url => url.trim().replace(/\/+$/, '')).filter(Boolean))]
      .map(url => ({ url, failures: 0, disabledUntil: 0, successCount: 0 }));
    this.currentIndex = 0;
    this.baseURL = '/api';
    this.timeout = 15000;
    this.transport = transport;
    this.now = now;
  }

  getActiveNodes() {
    return this.nodes.filter(node => node.disabledUntil <= this.now());
  }

  async request(method, path, options = {}) {
    method = method.toUpperCase();
    const activeNodes = this.getActiveNodes();
    if (!activeNodes.length) {
      const error = new Error('所有后端节点暂时不可用，请稍后重试');
      error.code = 'ERR_BACKEND_UNAVAILABLE';
      throw error;
    }

    // Each request owns its attempt order, even while other requests advance the cursor.
    const start = this.currentIndex % activeNodes.length;
    this.currentIndex = (start + 1) % activeNodes.length;
    const attempts = readMethods.has(method) ? activeNodes.length : 1;
    for (let i = 0; i < attempts; i++) {
      const node = activeNodes[(start + i) % activeNodes.length];
      try {
        const response = await this.transport({
          ...options,
          method,
          url: node.url + this.baseURL + path,
          timeout: options.timeout ?? this.timeout,
        }, path);
        node.failures = 0;
        node.disabledUntil = 0;
        node.successCount++;
        return response;
      } catch (error) {
        if (!isNodeFailure(error)) throw error;
        node.failures++;
        if (node.failures >= 3) node.disabledUntil = this.now() + 60_000;
        // Keep the original Axios error, including status, headers and server response.
        if (i === attempts - 1) throw error;
      }
    }
  }

  get() {
    return (path, params) => this.request('GET', path, { params: normalizeParams(params) });
  }

  post() {
    return (path, data) => this.request('POST', path, { data });
  }

  put() {
    return (path, data) => this.request('PUT', path, { data });
  }

  delete() {
    return (path, params) => {
      // Bulk deletion supplies a JSON body; snapshot deletion uses query parameters.
      const options = params && typeof params === 'object' && ('data' in params || 'params' in params)
        ? params
        : { params };
      return this.request('DELETE', path, options);
    };
  }
}

export function createAuthenticatedTransport({ transport, getAuth }) {
  return async (config, path) => {
    const { token, tenant } = getAuth();
    const isLogin = path.split('?')[0] === '/auth/login';
    const headers = { 'Content-Type': 'application/json', ...config.headers };
    if (token && !isLogin) headers.Authorization = `Bearer ${token}`;
    if (tenant?.id && !isLogin) headers['X-Tenant-Id'] = tenant.id;
    try {
      const response = await transport({ ...config, headers });
      return response.data;
    } catch (error) {
      // Ignore stale responses from the previous session after signing in again.
      if (error.response?.status === 401 && token && !isLogin && getAuth().token === token) {
        getAuth().logout();
      }
      throw error;
    }
  };
}
