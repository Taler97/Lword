/** 本服务错误码（设计稿 §2.13），信封与 word-service 一致：{code,message,data}。 */
export const Codes = {
  INVALID_PARAM: 10001,
  BATCH_TOO_LARGE: 10002,
  UNAUTHORIZED: 20001,
  TOKEN_EXPIRED: 20002,
  RATE_LIMITED: 20005,
  FORBIDDEN: 30001,
  NOT_FOUND: 40401,
  CANVAS_CONFLICT: 40901,
  INTERNAL: 90001,
  UNAVAILABLE: 90002,
  DOWNSTREAM: 90003,
  GRAMMAR_PARSE_FAILED: 90004,
} as const;

export type Envelope<T> = { code: number; message: string; data: T };

export type ErrorBody = Envelope<null> & { details?: unknown };

export function ok<T>(data: T): Envelope<T> {
  return { code: 0, message: 'ok', data };
}

export class AppError extends Error {
  readonly status: number;
  readonly code: number;
  readonly details: unknown;

  constructor(status: number, code: number, message: string, details?: unknown) {
    super(message);
    this.name = 'AppError';
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

export const invalidParam = (message: string, details?: unknown): AppError =>
  new AppError(400, Codes.INVALID_PARAM, message, details);

/** 批量/载荷超限：默认 400；画布超过 256KB 时设计稿要求 413（§2.8）。 */
export const tooLarge = (message: string, details?: unknown, status = 400): AppError =>
  new AppError(status, Codes.BATCH_TOO_LARGE, message, details);

export const unauthorized = (message = 'unauthorized'): AppError =>
  new AppError(401, Codes.UNAUTHORIZED, message);

export const forbidden = (message = 'forbidden'): AppError =>
  new AppError(403, Codes.FORBIDDEN, message);

export const notFound = (message = 'article not found', details?: unknown): AppError =>
  new AppError(404, Codes.NOT_FOUND, message, details);

export const rateLimited = (): AppError => new AppError(429, Codes.RATE_LIMITED, 'too many requests');

export const unavailable = (message = 'database unavailable'): AppError =>
  new AppError(503, Codes.UNAVAILABLE, message);

/** 下游（word/srs）超时或 5xx：调用方应当降级，不是本服务的 bug。 */
export const downstream = (message: string, details?: unknown): AppError =>
  new AppError(502, Codes.DOWNSTREAM, message, details);

export const grammarParseFailed = (message = 'grammar parse failed'): AppError =>
  new AppError(502, Codes.GRAMMAR_PARSE_FAILED, message);

/** 把任意异常折算成 (HTTP 状态, 信封)。未分类异常不回细节，只留 request_id。 */
export function toErrorResponse(err: unknown, requestId: string): { status: number; body: ErrorBody } {
  if (err instanceof AppError) {
    const body: ErrorBody = { code: err.code, message: err.message, data: null };
    if (err.details !== undefined) {
      body.details = err.details;
    }
    return { status: err.status, body };
  }
  return {
    status: 500,
    body: { code: Codes.INTERNAL, message: `internal error (request_id=${requestId})`, data: null },
  };
}
