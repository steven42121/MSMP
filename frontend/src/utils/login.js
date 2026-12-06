export function loginReturnTo(from) {
  const pathname = from?.pathname;
  if (typeof pathname !== 'string' || !pathname.startsWith('/') || pathname.startsWith('//') || pathname.includes('\\') || pathname === '/login') {
    return '/dashboard';
  }
  return pathname + (from.search || '') + (from.hash || '');
}

export function loginErrorMessage(error) {
  if (error.response?.status === 401) return '用户名或密码错误，请重新输入';
  const serverError = error.response?.data?.error;
  if (typeof serverError === 'string' && serverError) return serverError;
  if (error.code === 'ERR_BACKEND_UNAVAILABLE') return error.message;
  if (!error.response) return '无法连接服务器，请检查网络后重试';
  return '登录失败，请稍后重试';
}
