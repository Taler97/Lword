import type { ApiEnvelope } from './types';

/** A structured API failure; `data` is especially useful for canvas 409 conflicts. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: number;
  readonly details: unknown;
  readonly data: unknown;

  constructor(
    message: string,
    options: { status?: number; code?: number; details?: unknown; data?: unknown } = {},
  ) {
    super(message);
    this.name = 'ApiError';
    this.status = options.status ?? 0;
    this.code = options.code ?? 0;
    this.details = options.details;
    this.data = options.data;
  }
}

export function isAbortError(error: unknown): boolean {
  return (
    (error instanceof DOMException && error.name === 'AbortError') ||
    (error instanceof Error && error.name === 'AbortError')
  );
}

export interface ApiOptions extends Omit<RequestInit, 'body'> {
  token?: string | null;
  body?: unknown;
  onUnauthorized?: () => void;
}

function isEnvelope(value: unknown): value is ApiEnvelope<unknown> {
  return (
    typeof value === 'object' &&
    value !== null &&
    typeof (value as { code?: unknown }).code === 'number' &&
    typeof (value as { message?: unknown }).message === 'string'
  );
}

function isUnauthorized(status: number, code: number | undefined): boolean {
  return status === 401 || code === 20001 || code === 20002;
}

/**
 * Same-origin API fetch with bearer injection and one shared 401 path.
 * Tokens only live in memory/sessionStorage; they are never placed in a URL.
 */
export async function apiFetch<T>(path: string, options: ApiOptions = {}): Promise<T> {
  const { token, body, onUnauthorized, headers, ...init } = options;
  const requestHeaders = new Headers(headers);
  requestHeaders.set('Accept', 'application/json');
  if (body !== undefined) {
    requestHeaders.set('Content-Type', 'application/json');
  }
  if (token) {
    requestHeaders.set('Authorization', `Bearer ${token}`);
  }

  let response: Response;
  try {
    response = await fetch(path, {
      ...init,
      headers: requestHeaders,
      ...(body !== undefined ? { body: JSON.stringify(body) } : {}),
    });
  } catch (error) {
    if (error instanceof DOMException && error.name === 'AbortError') {
      throw error;
    }
    throw new ApiError('无法连接阅读服务，请检查网络后重试。', { status: 0 });
  }

  const text = await response.text();
  let envelope: ApiEnvelope<unknown> | null = null;
  if (text) {
    try {
      const parsed: unknown = JSON.parse(text);
      if (isEnvelope(parsed)) envelope = parsed;
    } catch {
      // A reverse proxy may return HTML/plain text for an upstream failure.
    }
  }

  const code = envelope?.code;
  if (isUnauthorized(response.status, code)) {
    onUnauthorized?.();
    throw new ApiError(envelope?.message || '登录已失效，请重新登录。', {
      status: response.status,
      code: code ?? 20001,
      details: envelope?.details,
      data: envelope?.data,
    });
  }

  if (!response.ok || (envelope && envelope.code !== 0)) {
    const message =
      envelope?.message ||
      (response.status === 413
        ? '画布数据过大，服务端拒绝保存。'
        : `请求失败（HTTP ${response.status}）。`);
    throw new ApiError(message, {
      status: response.status,
      code: code ?? 0,
      details: envelope?.details,
      data: envelope?.data,
    });
  }

  if (!envelope) {
    if (text.trim() === '') return undefined as T;
    throw new ApiError('服务端返回了无法识别的响应。', { status: response.status });
  }
  return envelope.data as T;
}

/** Smaller helper used by the unauthenticated login form and tests. */
export function apiPost<T>(path: string, body?: unknown, token?: string | null): Promise<T> {
  return apiFetch<T>(path, { method: 'POST', body, token });
}
