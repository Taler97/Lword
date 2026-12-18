import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import type { FastifyInstance } from 'fastify';
import { buildApp } from '../../src/app.js';
import { FakeSrs, FakeWord, MemoryRepo, fakeVerifier, testConfig } from './fakes.js';

const AUTH = { authorization: 'Bearer good' };
const ENDPOINT = '/read/articles/a_000001/lookup';
const BODY_LIMIT = 256 * 1024 + 16 * 1024;

let app: FastifyInstance;

beforeEach(async () => {
  app = buildApp({
    config: testConfig,
    repo: new MemoryRepo(),
    srs: new FakeSrs(),
    word: new FakeWord(),
    verifier: fakeVerifier(),
  });
  await app.ready();
});

afterEach(async () => {
  await app.close();
});

async function postJson(payload: string, headers: Record<string, string> = {}) {
  return app.inject({
    method: 'POST',
    url: ENDPOINT,
    headers: { ...AUTH, 'content-type': 'application/json', ...headers },
    payload,
  });
}

describe('Fastify 传输层解析错误 → 固定信封（#12）', () => {
  it('非法 JSON → 400 / 10001 "请求体不是合法的 JSON"', async () => {
    const response = await postJson('{"form":');

    expect(response.statusCode).toBe(400);
    expect(response.json()).toEqual({ code: 10001, message: '请求体不是合法的 JSON', data: null });
    expect(response.body).not.toContain('Unexpected');
  });

  it('空 JSON 请求体 → 400 / 10001 "请求体为空"', async () => {
    const response = await postJson('');

    expect(response.statusCode).toBe(400);
    expect(response.json()).toEqual({ code: 10001, message: '请求体为空', data: null });
    expect(response.body).not.toContain('Body cannot be empty');
  });

  it('非法 Content-Length → 400 / 10001 "请求体长度非法"', async () => {
    // 声明 5 字节，实际发 2 字节（'{}'）。
    const response = await postJson('{}', { 'content-length': '5' });

    expect(response.statusCode).toBe(400);
    expect(response.json()).toEqual({ code: 10001, message: '请求体长度非法', data: null });
  });

  it('超过 bodyLimit 的请求体 → 413 / 10002 "请求体过大"', async () => {
    const payload = JSON.stringify({ form: 'a'.repeat(300 * 1024) });
    expect(Buffer.byteLength(payload)).toBeGreaterThan(BODY_LIMIT);

    const response = await postJson(payload);

    expect(response.statusCode).toBe(413);
    expect(response.json()).toEqual({ code: 10002, message: '请求体过大', data: null });
    expect(response.statusCode).not.toBe(500);
  });
});
