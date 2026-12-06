export const pluginCategories = {
  probe: '可用性探测',
  collector: '指标采集',
  notifier: '告警通知',
};

export function filterPlugins(plugins, type, search) {
  const terms = search.trim().toLowerCase().split(/\s+/).filter(Boolean);
  return plugins.filter((plugin) => {
    if (type !== 'all' && plugin.type !== type) return false;
    const haystack = [plugin.id, plugin.name, plugin.description, plugin.driver, pluginCategories[plugin.type]].join(' ').toLowerCase();
    return terms.every((term) => haystack.includes(term));
  });
}

export function configDefaults(meta) {
  return Object.fromEntries((meta?.config_fields ?? [])
    .filter((field) => field.default !== undefined)
    .map((field) => [field.key, String(field.default)]));
}

// Only submit fields declared by the selected plugin, including when switching editors.
export function pluginConfig(meta, values = {}) {
  return Object.fromEntries((meta?.config_fields ?? [])
    .filter((field) => values?.[field.key] != null)
    .map((field) => [field.key, String(values[field.key])]));
}

export function probeMeta(types, type) {
  return types.find((meta) => meta.probe_type === (type === 'https' ? 'http' : type));
}

export function probeOptions(types) {
  return types.flatMap((meta) => meta.probe_type === 'http'
    ? [{ value: 'http', label: 'HTTP' }, { value: 'https', label: 'HTTPS' }]
    : [{ value: meta.probe_type, label: meta.name }]);
}
