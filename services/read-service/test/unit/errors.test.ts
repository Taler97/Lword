import { describe, expect, it } from 'vitest';
import { AppError, Codes, toErrorResponse } from '../../src/http/errors.js';

const transportCases: Array<[string, number, number, string]> = [
  ['FST_ERR_CTP_INVALID_JSON_BODY', 400, Codes.INVALID_PARAM, '请求体不是合法的 JSON'],
  ['FST_ERR_CTP_EMPTY_JSON_BODY', 400, Codes.INVALID_PARAM, '请求体为空'],
  ['FST_ERR_CTP_INVALID_CONTENT_LENGTH', 400, Codes.INVALID_PARAM, '请求体长度非法'],
  ['FST_ERR_CTP_BODY_TOO_LARGE', 413, Codes.BATCH_TOO_LARGE, '请求体过大'],
];

describe('toErrorResponse 传输层错误映射（#12）', () => {
  it.each(transportCases)(
    '%s → %i / %i，固定文案且不泄漏原始 message',
    (errorCode, status, code, message) => {
      const err = Object.assign(new Error('raw fastify error text'), { code: errorCode });
      expect(toErrorResponse(err, 'req-1')).toEqual({
        status,
        body: { code, message, data: null },
      });
    },
  );

  it('只认 code：同 code 不同 message 输出完全相同的信封', () => {
    const first = Object.assign(new Error('one raw message'), { code: 'FST_ERR_CTP_INVALID_JSON_BODY' });
    const second = Object.assign(new Error('another raw message'), { code: 'FST_ERR_CTP_INVALID_JSON_BODY' });
    expect(toErrorResponse(first, 'req-1')).toEqual(toErrorResponse(second, 'req-2'));
  });

  it('其它非 AppError（含未列入的 Fastify code）保持 500 / 90001，只带 request_id', () => {
    expect(toErrorResponse(new Error('boom'), 'req-abc')).toEqual({
      status: 500,
      body: { code: Codes.INTERNAL, message: 'internal error (request_id=req-abc)', data: null },
    });

    const unlisted = Object.assign(new Error('unsupported media type'), {
      code: 'FST_ERR_CTP_INVALID_MEDIA_TYPE',
    });
    expect(toErrorResponse(unlisted, 'req-abc')).toEqual({
      status: 500,
      body: { code: Codes.INTERNAL, message: 'internal error (request_id=req-abc)', data: null },
    });
  });

  it('AppError 原样映射（含 details），不被传输层映射影响', () => {
    const appError = new AppError(400, Codes.INVALID_PARAM, 'custom message', { field: 'form' });
    expect(toErrorResponse(appError, 'req-1')).toEqual({
      status: 400,
      body: { code: Codes.INVALID_PARAM, message: 'custom message', data: null, details: { field: 'form' } },
    });
  });
});
