// 无构建版标准 HTTP 核心（与 .github/web-presets/http-client.ts 的行为契约对齐）：
// 统一超时、调用方 signal 合并、文本/JSON 读取、错误形状与 credentials 策略。
// chaxin 没有 TypeScript/打包器，因此在本仓维护等价 JS 副本，不纳入 TS 逐字节同步。

const DEFAULT_TIMEOUT_MS = 30_000;

export class ApiError extends Error {
  constructor(init) {
    super(init.message);
    this.name = 'ApiError';
    this.status = init.status;
    this.code = init.code ?? null;
    this.body = init.body;
  }
}

export function createHttpClient(options = {}) {
  const {
    baseUrl,
    timeoutMs = DEFAULT_TIMEOUT_MS,
    credentials = 'same-origin',
    headers: defaultHeaders,
    onUnauthorized,
    resolveErrorMessage,
    resolveErrorCode,
    normalize = defaultNormalize,
    fallbackErrorMessage = defaultFallbackErrorMessage,
  } = options;

  async function request(path, requestOptions = {}) {
    const {
      timeoutMs: callTimeoutMs,
      signal: callerSignal,
      headers,
      ...init
    } = requestOptions;
    const effectiveTimeout = callTimeoutMs ?? timeoutMs;

    const signals = [];
    let timeoutSignal = null;
    if (effectiveTimeout > 0) {
      timeoutSignal = AbortSignal.timeout(effectiveTimeout);
      signals.push(timeoutSignal);
    }
    if (callerSignal) signals.push(callerSignal);

    const signal =
      signals.length === 0
        ? undefined
        : signals.length === 1
          ? signals[0]
          : AbortSignal.any(signals);

    let response;
    try {
      response = await fetch(joinUrl(baseUrl, path), {
        ...init,
        credentials,
        headers: mergeHeaders(defaultHeaders, headers),
        signal,
      });
    } catch (err) {
      if (callerSignal?.aborted && isAbortError(err)) throw err;
      if (isAbortError(err)) {
        const timedOut = timeoutSignal?.aborted === true && callerSignal?.aborted !== true;
        throw new ApiError({
          status: 0,
          code: timedOut ? 'TIMEOUT' : 'ABORTED',
          message: timedOut ? `请求超时（${effectiveTimeout}ms）` : '请求已取消',
        });
      }
      throw new ApiError({
        status: 0,
        code: 'NETWORK',
        message: err instanceof Error ? err.message : '网络请求失败',
      });
    }

    const text = await response.text();
    const parsed = parseJson(text);
    const ctx = {
      response,
      status: response.status,
      text,
      json: parsed.value,
      jsonOk: parsed.ok,
    };

    if (!response.ok) {
      const message = resolveErrorMessage?.(ctx) || fallbackErrorMessage(ctx);
      const error = new ApiError({
        status: response.status,
        code: resolveErrorCode?.(ctx) ?? null,
        message,
        body: parsed.ok ? parsed.value : text,
      });
      if (response.status === 401 && onUnauthorized) await onUnauthorized(error);
      throw error;
    }

    return normalize(ctx);
  }

  return { request };
}

export const http = createHttpClient();

export function defaultNormalize(ctx) {
  if (ctx.status === 204) return undefined;
  const contentType = ctx.response.headers.get('content-type') ?? '';
  if (!contentType.includes('application/json')) return ctx.text;
  if (ctx.text === '') return undefined;
  return ctx.jsonOk ? ctx.json : ctx.text;
}

function defaultFallbackErrorMessage(ctx) {
  return `HTTP ${ctx.status}${ctx.text ? `: ${ctx.text.slice(0, 200)}` : ''}`;
}

function joinUrl(baseUrl, path) {
  if (!baseUrl) return path;
  if (/^https?:\/\//i.test(path)) return path;
  return baseUrl.replace(/\/+$/, '') + (path.startsWith('/') ? path : `/${path}`);
}

function mergeHeaders(base, extra) {
  const merged = new Headers(base);
  new Headers(extra).forEach((value, key) => merged.set(key, value));
  return merged;
}

function parseJson(text) {
  if (text === '') return { value: undefined, ok: false };
  try {
    return { value: JSON.parse(text), ok: true };
  } catch {
    return { value: undefined, ok: false };
  }
}

function isAbortError(err) {
  // AbortSignal.timeout() 在 Chrome/Node 中以 name=TimeoutError 的 DOMException reject。
  return (
    err instanceof DOMException &&
    (err.name === 'AbortError' || err.name === 'TimeoutError')
  );
}
