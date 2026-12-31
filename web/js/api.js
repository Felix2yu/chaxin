// API 客户端：封装 /api 下的所有接口。与后端 REST 契约严格一致。

import { createHttpClient } from './http.js';

const httpClient = createHttpClient({
  baseUrl: '/api',
  timeoutMs: 30_000,
  credentials: 'same-origin',
  headers: { 'Content-Type': 'application/json' },
  resolveErrorMessage(ctx) {
    if (
      ctx.jsonOk &&
      ctx.json &&
      typeof ctx.json === 'object' &&
      typeof ctx.json.error === 'string'
    ) {
      return ctx.json.error;
    }
    return `请求失败 (${ctx.status})`;
  },
});

async function request(path, options = {}) {
  return httpClient.request(path, options);
}

export const api = {
  health: () => request('/health'),

  getSettings: () => request('/settings'),
  saveSettings: (s) =>
    request('/settings', { method: 'PUT', body: JSON.stringify(s) }),

  // monitored 传 true/false，转换为后端接受的 "1"/"0"
  listRepos: (params = {}) => {
    const q = new URLSearchParams();
    if (params.query) q.set('query', params.query);
    if (params.language) q.set('language', params.language);
    if (typeof params.monitored === 'boolean')
      q.set('monitored', params.monitored ? '1' : '0');
    // 服务端默认不返回 Release Notes 正文，列表页无需额外参数
    const suffix = q.toString() ? '?' + q.toString() : '';
    return request('/repos' + suffix);
  },
  addRepo: (fullName) =>
    request('/repos', {
      method: 'POST',
      body: JSON.stringify({ full_name: fullName }),
    }),
  setMonitored: (id, monitored, ignorePattern, trackTags) => {
    const body = { monitored };
    if (ignorePattern !== undefined) body.ignore_pattern = ignorePattern;
    if (trackTags !== undefined) body.track_tags = trackTags;
    return request('/repos/' + id, {
      method: 'PATCH',
      body: JSON.stringify(body),
    });
  },
  batchMonitor: (ids, monitored) =>
    request('/repos/batch-monitor', {
      method: 'POST',
      body: JSON.stringify({ ids, monitored }),
    }),
  deleteRepo: (id) => request('/repos/' + id, { method: 'DELETE' }),

  syncStars: () => request('/repos/sync-stars', { method: 'POST' }),
  syncStarsStatus: () => request('/repos/sync-stars/status'),

  listNotifications: (params = {}) => {
    const q = new URLSearchParams();
    if (params.limit) q.set('limit', String(params.limit));
    if (params.query) q.set('query', params.query);
    if (params.status) q.set('status', params.status);
    if (params.light) q.set('light', '1');
    const suffix = q.toString() ? '?' + q.toString() : '';
    return request('/notifications' + suffix);
  },
  getNotification: (id) => request('/notifications/' + id),
  retryNotification: (id) =>
    request('/notifications/' + id + '/retry', { method: 'POST' }),

  translate: (text, targetLang, engine) =>
    request('/translate', {
      method: 'POST',
      body: JSON.stringify({
        text,
        target_lang: targetLang,
        engine,
      }),
    }),

  testNotification: (title, message) =>
    request('/test-notification', {
      method: 'POST',
      body: JSON.stringify({ title, message }),
    }),

  backup: () => request('/backup'),
  restore: (b) =>
    request('/restore', { method: 'POST', body: JSON.stringify(b) }),

  runMonitor: () =>
    request('/monitor/run', { method: 'POST', timeoutMs: 180_000 }),
};
