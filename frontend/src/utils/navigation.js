// Shared by the router and navigation so visible pages use the same role policy.
export const pageRoutes = [
  { path: '/dashboard', label: '仪表盘' },
  { path: '/hosts', label: '主机管理' },
  { path: '/hosts/:uuid', label: '主机详情', menuKey: '/hosts', hidden: true },
  { path: '/hosts/:uuid/assets', label: '资产清单', menuKey: '/hosts', hidden: true },
  { path: '/monitor', label: '监控' },
  { path: '/tasks', label: '任务' },
  { path: '/tasks/:id', label: '任务详情', menuKey: '/tasks', hidden: true },
  { path: '/alerts', label: '告警' },
  { path: '/alert-rules', label: '告警规则', adminOnly: true },
  { path: '/agent-tokens', label: 'Agent 接入', adminOnly: true },
  { path: '/ai-chat', label: 'AI 助手' },
  { path: '/probes', label: '可用性探测' },
  { path: '/backup-probes', label: '备份探测', adminOnly: true },
  { path: '/cron-jobs', label: '定时任务', adminOnly: true },
  { path: '/plugins', label: '插件', adminOnly: true },
  { path: '/cluster-nodes', label: '集群节点', adminOnly: true },
  { path: '/security', label: '网络安全', adminOnly: true },
  { path: '/tenants', label: '租户', adminOnly: true },
  { path: '/users', label: '用户', adminOnly: true },
  { path: '/audit-logs', label: '审计日志', adminOnly: true },
  { path: '/settings', label: '设置' },
  { path: '/llm-config', label: 'LLM 智能配置', adminOnly: true, menuKey: '/settings', hidden: true },
];

export function getVisibleNavigation(user) {
  return pageRoutes.filter((route) => !route.hidden && (!route.adminOnly || user?.role === 'admin'));
}

export function getPageNavigation(pathname) {
  const segments = pathname.replace(/\/+$/, '').split('/');
  const route = pageRoutes.find(({ path }) => {
    const pattern = path.split('/');
    return pattern.length === segments.length && pattern.every((part, index) => (
      part.startsWith(':') ? Boolean(segments[index]) : part === segments[index]
    ));
  });
  return route ? { label: route.label, menuKey: route.menuKey || route.path } : { label: '页面不存在', menuKey: null };
}
