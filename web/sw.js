/*
 * 察新 Service Worker —— 依据 pwa-preset/sw-template.js（契约见 ../../PWA规范.md）
 *
 * 构建时由 web/build.sh 把 __BUILD_VERSION__ 替换为 git short SHA（或时间戳）。
 * 版本变化的唯一目的：让缓存名变，从而在 activate 阶段淘汰旧缓存。
 *
 * 行为契约：
 *   1) 缓存名版本化，壳与 API 分缓存，activate 按前缀批量删旧；
 *   2) app shell 与全部静态产物（JS/CSS/manifest）预缓存；
 *   3) 导航请求 network-first（带超时），失败回落缓存、离线页；
 *   4) API GET：network-first（带超时），失败回落缓存，独立缓存且有条目上限；
 *   5) 静态资源：cache-first；
 *   6) 离线兜底 offline.html；
 *   7) 收到 SKIP_WAITING 消息可即时接管。
 */
const BUILD_VERSION = '__BUILD_VERSION__';
const CACHE_PREFIX = 'chaxin';
const SHELL_CACHE = `${CACHE_PREFIX}-shell-${BUILD_VERSION}`;
const API_CACHE = `${CACHE_PREFIX}-api-${BUILD_VERSION}`;
const KEEP = new Set([SHELL_CACHE, API_CACHE]);
const MAX_API_ENTRIES = 200;
const NET_TIMEOUT_MS = 8000;

const SHELL_ASSETS = ['/', '/offline.html'];

// 本应用无打包器、文件名不带哈希，但缓存随版本号整批替换，因此可安全全量预缓存。
// 首次访问时 SW 尚未接管页面，运行时 cache-first 来不及保存这些文件；
// 不预缓存的话首次离线打开就会壳在而脚本 404 → 白屏。
// 新增 js 文件时必须同步此清单（web/build.sh 会校验）。
const PRECACHE_ASSETS = [
  '/styles.css',
  '/manifest.webmanifest',
  '/js/api.js',
  '/js/app.js',
  '/js/confirm.js',
  '/js/http.js',
  '/js/router.js',
  '/js/theme.js',
  '/js/ui.js',
  '/js/views/dashboard.js',
  '/js/views/notifications.js',
  '/js/views/repos.js',
  '/js/views/settings.js'
];

function fetchWithTimeout(request) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), NET_TIMEOUT_MS);
  return fetch(request, { signal: controller.signal }).finally(() => clearTimeout(timer));
}

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches.open(SHELL_CACHE).then(async (cache) => {
      await cache.addAll(SHELL_ASSETS);
      await Promise.all(
        PRECACHE_ASSETS.map((url) =>
          cache.add(new Request(url, { cache: 'reload' })).catch(() => undefined)
        )
      );
    })
  );
  self.skipWaiting();
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys().then((keys) =>
      Promise.all(
        keys
          .filter((k) => k.startsWith(`${CACHE_PREFIX}-`) && !KEEP.has(k))
          .map((k) => caches.delete(k))
      )
    )
  );
  self.clients.claim();
});

self.addEventListener('message', (event) => {
  if (event.data === 'SKIP_WAITING') self.skipWaiting();
});

/** 写 API 缓存并裁剪到上限（FIFO）。 */
async function putWithLimit(request, response) {
  const cache = await caches.open(API_CACHE);
  await cache.put(request, response);
  const keys = await cache.keys();
  if (keys.length > MAX_API_ENTRIES) {
    for (const k of keys.slice(0, keys.length - MAX_API_ENTRIES)) {
      await cache.delete(k);
    }
  }
}

self.addEventListener('fetch', (event) => {
  const { request } = event;
  if (request.method !== 'GET') return;

  const url = new URL(request.url);
  if (url.origin !== self.location.origin) return;

  // 导航：network-first（带超时），失败回落缓存/离线页
  if (request.mode === 'navigate') {
    event.respondWith(
      fetchWithTimeout(request)
        .then((res) => {
          if (res.ok) {
            const clone = res.clone();
            caches.open(SHELL_CACHE).then((c) => c.put(request, clone));
          }
          return res;
        })
        .catch(async () => {
          const cache = await caches.open(SHELL_CACHE);
          return (
            (await cache.match(request)) ||
            (await cache.match('/')) ||
            (await cache.match('/offline.html'))
          );
        })
    );
    return;
  }

  // API GET：network-first + 缓存回落 + 条目上限
  if (url.pathname.startsWith('/api/')) {
    event.respondWith(
      fetchWithTimeout(request)
        .then((res) => {
          if (res.ok) putWithLimit(request, res.clone());
          return res;
        })
        .catch(async () => {
          const cache = await caches.open(API_CACHE);
          return (await cache.match(request)) || Response.error();
        })
    );
    return;
  }

  // 静态资源：cache-first（命中壳缓存直接返回，未命中再走网络并回填）
  event.respondWith(
    caches.open(SHELL_CACHE).then(async (cache) => {
      const cached = await cache.match(request);
      if (cached) return cached;
      const res = await fetchWithTimeout(request);
      if (res.ok) cache.put(request, res.clone()).catch(() => undefined);
      return res;
    })
  );
});
