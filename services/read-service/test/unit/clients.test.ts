import { afterEach, describe, expect, it, vi } from 'vitest';
import { HttpSrsClient, toWordUid } from '../../src/clients/srs.js';
import { HttpWordClient } from '../../src/clients/word.js';
import { ServiceTokenProvider } from '../../src/clients/service-token.js';
import { testConfig } from '../contract/fakes.js';

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'content-type': 'application/json' },
  });
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('ServiceTokenProvider', () => {
  it('POST client creds、缓存并在到期前刷新', async () => {
    let now = 1_000_000;
    const fetchImpl = vi
      .fn()
      .mockResolvedValueOnce(json({ code: 0, data: { access_token: 't1', expires_in: 900 } }))
      .mockResolvedValueOnce(json({ code: 0, data: { access_token: 't2', expires_in: 900 } }));
    const provider = new ServiceTokenProvider({
      authServiceUrl: 'http://auth.local:8001/',
      clientId: 'read-service',
      clientSecret: 'secret-value',
      fetchImpl: fetchImpl as unknown as typeof fetch,
      now: () => now,
    });
    const [a, b] = await Promise.all([provider.getToken(), provider.getToken()]);
    expect([a, b]).toEqual(['t1', 't1']);
    expect(fetchImpl).toHaveBeenCalledTimes(1);
    const [url, init] = fetchImpl.mock.calls[0] as [string, RequestInit];
    expect(url).toBe('http://auth.local:8001/auth/service-token');
    expect(init.method).toBe('POST');
    expect(JSON.parse(String(init.body))).toEqual({ client_id: 'read-service', client_secret: 'secret-value' });
    now += 869_999;
    expect(await provider.getToken()).toBe('t1');
    expect(fetchImpl).toHaveBeenCalledTimes(1);
    now += 1;
    expect(await provider.getToken()).toBe('t2');
    expect(fetchImpl).toHaveBeenCalledTimes(2);
  });

  it('缺少 client 凭据时报错，不发请求', async () => {
    const provider = new ServiceTokenProvider({ authServiceUrl: 'http://auth.local', clientId: null, clientSecret: null });
    await expect(provider.getToken()).rejects.toThrow(/credentials/);
  });

  it('拒绝非零 code 或缺 token 的响应', async () => {
    const fetchImpl = vi.fn().mockResolvedValue(json({ code: 0, data: { access_token: '', expires_in: 900 } }));
    const provider = new ServiceTokenProvider({
      authServiceUrl: 'http://auth.local', clientId: 'read-service', clientSecret: 'x',
      fetchImpl: fetchImpl as unknown as typeof fetch,
    });
    await expect(provider.getToken()).rejects.toThrow(/missing access_token/);
  });
});

describe('HttpWordClient', () => {
  it('normalize 用 GET 真实 word-service 路径，带 service token', async () => {
    const fetchMock = vi.fn().mockResolvedValue(json({ code: 0, data: { form: 'ice cream', best: null, ambiguous: false, truncated: false, matched: [] } }));
    vi.stubGlobal('fetch', fetchMock);
    const tokens = { getToken: vi.fn(async () => 'svc-word-token') };
    const client = new HttpWordClient(testConfig, tokens);
    await client.normalize('ice cream');
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe('http://127.0.0.1:1/words/internal/normalize?form=ice%20cream');
    expect(init.method).toBe('GET');
    expect(new Headers(init.headers).get('authorization')).toBe('Bearer svc-word-token');
  });

  it('batch 用 POST /words/internal/batch 并发送 {word_ids}', async () => {
    const fetchMock = vi.fn().mockResolvedValue(json({ code: 0, data: { items: [], missing: [] } }));
    vi.stubGlobal('fetch', fetchMock);
    const client = new HttpWordClient(testConfig, { getToken: async () => 'svc-word-token' });
    await client.batch(['w_00000001']);
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe('http://127.0.0.1:1/words/internal/batch');
    expect(init.method).toBe('POST');
    expect(JSON.parse(String(init.body))).toEqual({ word_ids: ['w_00000001'] });
  });

  it('5xx 重试一次，4xx 不重试', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce(json({ code: 90001 }, 500)).mockResolvedValueOnce(json({ code: 0, data: { items: [], missing: [] } })));
    const client = new HttpWordClient(testConfig, { getToken: async () => 'svc-word-token' });
    await expect(client.batch(['w_00000001'])).resolves.toEqual({ items: [], missing: [] });
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(json({ code: 10001 }, 400)));
    await expect(client.batch(['w_00000001'])).rejects.toMatchObject({ status: 502, code: 90003 });
  });
});

describe('HttpSrsClient', () => {
  it('states/batch 用 service token，并发送数字 user_id', async () => {
    const fetchMock = vi.fn().mockResolvedValue(json({ code: 0, data: { states: [
      { word_id: 'w_00000001', last_result: 'good' },
      { word_id: 'w_00000002', last_result: 'again' },
    ] } }));
    vi.stubGlobal('fetch', fetchMock);
    const client = new HttpSrsClient(testConfig, { getToken: async () => 'svc-srs-token' });
    const view = await client.statesBatch(42n, ['w_00000001', 'w_00000001', 'w_00000002']);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe('http://127.0.0.1:1/srs/internal/states/batch');
    expect(new Headers(init.headers).get('authorization')).toBe('Bearer svc-srs-token');
    const body = JSON.parse(String(init.body));
    expect(body.user_id).toBe(42);
    expect(typeof body.user_id).toBe('number');
    expect(body.word_ids).toEqual(['w_00000001', 'w_00000002']);
    expect(view.get('w_00000001')?.last_result).toBe('good');
    expect(view.get('w_00000002')?.last_result).toBe('again');
  });

  it('notebook/add 用 read-service service token 调内部接口，并发送数字 user_id', async () => {
    const fetchMock = vi.fn().mockResolvedValue(json({ code: 0, data: { word_id: 'w_00000001', source: 'reading', added_at: '2026-12-16T08:00:00.000Z' } }));
    vi.stubGlobal('fetch', fetchMock);
    const tokens = { getToken: vi.fn(async () => 'svc-srs-token') };
    const client = new HttpSrsClient(testConfig, tokens);
    await client.addNotebook(42n, 'w_00000001');
    expect(tokens.getToken).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe('http://127.0.0.1:1/srs/internal/notebook/add');
    expect(new Headers(init.headers).get('authorization')).toBe('Bearer svc-srs-token');
    const body = JSON.parse(String(init.body));
    expect(body).toEqual({ user_id: 42, word_id: 'w_00000001', source: 'reading' });
    expect(typeof body.user_id).toBe('number');
  });

  it('notebook/add 的 service token 获取失败映射为下游 502', async () => {
    vi.stubGlobal('fetch', vi.fn());
    const client = new HttpSrsClient(testConfig, { getToken: async () => { throw new Error('auth down'); } });
    await expect(client.addNotebook(42n, 'w_00000001')).rejects.toMatchObject({ status: 502, code: 90003 });
  });

  it('service token 获取失败映射为下游 502，且 word uid 原样保留', async () => {
    vi.stubGlobal('fetch', vi.fn());
    const client = new HttpSrsClient(testConfig, { getToken: async () => { throw new Error('auth down'); } });
    await expect(client.statesBatch(42n, ['w_00000001'])).rejects.toMatchObject({ status: 502, code: 90003 });
    expect(toWordUid('w_00000001')).toBe('w_00000001');
    expect(toWordUid('42')).toBe('w_00000042');
  });
});
