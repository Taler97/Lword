import { describe, expect, it } from 'vitest';
import { Codes, toErrorResponse } from '../../src/http/errors.js';

describe('toErrorResponse', () => {
  it('Fastify 解析错误按 err.code 映射，忽略 err.message', () => {
    const cases = [
      ['FST_ERR_CTP_INVALID_JSON_BODY', 400, Codes.INVALID_PARAM, '请求体不是合法的 JSON'],
      ['FST_ERR_CTP_EMPTY_JSON_BODY', 400, Codes.INVALID_PARAM, '请求体为空'],
      ['FST_ERR_CTP_INVALID_CONTENT_LENGTH', 400, Codes.INVALID_PARAM, '请求体长度非法'],
      ['FST_ERR_CTP_BODY_TOO_LARGE', 413, Codes.BATCH_TOO_LARGE, '请求体过大'],
    ] as const;

    for (const [code, status, envelopeCode, message] of cases) {
      const result = toErrorResponse({ code, message: 'raw parser message' }, 'req-1');
      expect(result).toEqual({ status, body: { code: envelopeCode, message, data: null } });
      expect(JSON.stringify(result)).not.toContain('raw parser message');
    }
  });

  it('其它非 AppError 仍为 500 / 90001，且不泄露原始错误文本', () => {
    const result = toErrorResponse(new Error('secret database detail'), 'req-2');
    expect(result).toEqual({
      status: 500,
      body: { code: Codes.INTERNAL, message: 'internal error (request_id=req-2)', data: null },
    });
    expect(JSON.stringify(result)).not.toContain('secret database detail');
  });
});
