/** 本服务错误码（设计稿 §2.9），沿用 02 §0 的统一信封 {code,message,data}。 */
export const Codes = {
  INVALID_PARAM: 10001,
  BATCH_TOO_LARGE: 10002,
  UNAUTHORIZED: 20001,
  TOKEN_EXPIRED: 20002,
  RATE_LIMITED: 20005,
  FORBIDDEN: 30001,
  NOT_FOUND: 40401,
  INTERNAL: 90001,
  UNAVAILABLE: 90002,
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

export const batchTooLarge = (message: string, details?: unknown): AppError =>
  new AppError(400, Codes.BATCH_TOO_LARGE, message, details);

export const unauthorized = (message = 'unauthorized'): AppError =>
  new AppError(401, Codes.UNAUTHORIZED, message);

export const forbidden = (message = 'forbidden'): AppError =>
  new AppError(403, Codes.FORBIDDEN, message);

export const notFound = (message = 'word not found'): AppError =>
  new AppError(404, Codes.NOT_FOUND, message);

export const rateLimited = (): AppError => new AppError(429, Codes.RATE_LIMITED, 'too many requests');

export const unavailable = (message = 'database unavailable'): AppError =>
  new AppError(503, Codes.UNAVAILABLE, message);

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
