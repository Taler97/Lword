export interface RecordedRequest {
  url: string;
  pathname: string;
  search: string;
  method: string;
  body: unknown;
  headers: Record<string, string>;
  signal: AbortSignal | null;
}

interface EnvelopeOptions {
  status?: number;
  code?: number;
  message?: string;
  details?: unknown;
  data?: unknown;
}

/** A minimal fetch-compatible Response: api.ts only reads ok/status/text(). */
export function makeResponse(data: unknown, options: EnvelopeOptions = {}): Response {
  const status = options.status ?? 200;
  const code = options.code ?? (status >= 200 && status < 300 ? 0 : 40000);
  const message = options.message ?? (code === 0 ? 'ok' : '请求失败');
  const payloadData = options.data !== undefined ? options.data : data;
  const body = JSON.stringify({
    code,
    message,
    ...(payloadData !== undefined ? { data: payloadData } : {}),
    ...(options.details !== undefined ? { details: options.details } : {}),
  });
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => body,
  } as unknown as Response;
}

export function ok<T>(data: T): Response {
  return makeResponse(data);
}

export function apiFailure(
  message: string,
  options: { status?: number; code?: number; data?: unknown; details?: unknown } = {},
): Response {
  return makeResponse(undefined, {
    status: options.status ?? 500,
    code: options.code ?? options.status ?? 500,
    message,
    data: options.data,
    details: options.details,
  });
}

export function readRequest(
  input: RequestInfo | URL,
  init: RequestInit | undefined,
  _index: number,
): RecordedRequest {
  const rawUrl =
    typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
  const url = new URL(rawUrl, 'http://localhost');
  const headers: Record<string, string> = {};
  new Headers(init?.headers).forEach((value, key) => {
    headers[key] = value;
  });
  let body: unknown;
  if (typeof init?.body === 'string') {
    try {
      body = JSON.parse(init.body);
    } catch {
      body = init.body;
    }
  }
  return {
    url: url.href,
    pathname: url.pathname,
    search: url.search,
    method: (init?.method ?? 'GET').toUpperCase(),
    body,
    headers,
    signal: init?.signal instanceof AbortSignal ? init.signal : null,
  };
}

export function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}
