import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import type { FastifyInstance } from 'fastify';
import { buildApp } from '../../src/app.js';
import { USER_TOKEN, SERVICE_TOKEN, bearer, fakeVerifier } from '../helpers/auth.js';
import { testConfig } from '../helpers/config.js';
import { FakeWordRepository } from '../helpers/fake-repo.js';

let app: FastifyInstance;

beforeAll(async () => {
  const built = await buildApp({
    config: testConfig(),
    repo: new FakeWordRepository(),
    verifier: fakeVerifier(),
    now: () => Date.parse('2026-12-15T00:00:00.000Z'),
  });
  app = built.app;
});

afterAll(async () => {
  await app.close();
});

describe('GET /words/:word_id', () => {
  it('返回契约 §3.2 结构：词头 / 义项 / 例句分组 / 关系 / 词根 / 词形', async () => {
    const response = await app.inject({
      method: 'GET',
      url: '/words/w_00000042',
      headers: bearer(USER_TOKEN),
    });

    expect(response.statusCode).toBe(200);
    const body = response.json();
    expect(body.code).toBe(0);
    expect(body.message).toBe('ok');

    const data = body.data;
    expect(data.word_id).toBe('w_00000042');
    expect(data.lemma).toBe('record');
    expect(data.phonetic_uk).toBe('/ˈrekɔːd/');
    expect(data.phonetic_us).toBeNull();
    expect(data.freq_rank).toBe(812);
    expect(data.freq_band).toBe(1);
    expect(data.tags).toEqual(['cet4', 'gk']);

    expect(data.senses).toHaveLength(2);
    expect(data.senses[1]).toMatchObject({ no: 2, kind: 'sense', pos: 'v.', zh: '记录；录音' });

    expect(Object.keys(data.examples.by_sense)).toEqual(['1']);
    expect(data.examples.by_sense['1']).toHaveLength(2);
    expect(data.examples.by_sense['1'][0]).toMatchObject({
      example_id: '9001',
      source: 'wordnet',
      is_pair: false,
    });
    expect(data.examples.word_level).toHaveLength(1);
    expect(data.examples.word_level[0].example_id).toBe('9100');

    // 设计稿 §2.4：forms 过掉 lemma=true 那条，其余照原样返回（含 type）
    expect(data.forms).toEqual([
      { form: 'records', type: 'plural' },
      { form: 'recorded', type: 'past' },
    ]);
    expect(data.root).toEqual({
      morpheme_uid: 'm_000123',
      text: 'cord',
      kind: 'root',
      meaning_zh: '心',
      origin: 'latin',
      segments: ['re', 'cord'],
    });

    expect(data.relations.synonyms[0]).toMatchObject({
      word_id: 'w_00000091',
      lemma: 'chronicle',
      diff_tag: '语域',
      weight: 80,
      confidence: 0.91,
    });
    expect(data.relations.lookalikes.map((item: { word_id: string }) => item.word_id)).toEqual(['w_00000401']);
    expect(data.relations.antonyms).toEqual([]);
    expect(data.updated_at).toBe('2026-12-14T09:00:00.000Z');
  });

  it('同参数带 if-none-match 返回 304 且无正文', async () => {
    const first = await app.inject({ method: 'GET', url: '/words/w_00000042', headers: bearer(USER_TOKEN) });
    const etag = first.headers.etag;
    expect(typeof etag).toBe('string');

    const second = await app.inject({
      method: 'GET',
      url: '/words/w_00000042',
      headers: { ...bearer(USER_TOKEN), 'if-none-match': etag as string },
    });
    expect(second.statusCode).toBe(304);
    expect(second.body).toBe('');
  });

  it('未知词条 → 404 / 40401', async () => {
    const response = await app.inject({ method: 'GET', url: '/words/w_99999999', headers: bearer(USER_TOKEN) });
    expect(response.statusCode).toBe(404);
    expect(response.json()).toMatchObject({ code: 40401, data: null });
  });

  it('格式非法的 word_id → 400 / 10001', async () => {
    const response = await app.inject({ method: 'GET', url: '/words/42', headers: bearer(USER_TOKEN) });
    expect(response.statusCode).toBe(400);
    expect(response.json().code).toBe(10001);
    expect(response.json().details).toEqual({ field: 'word_id' });
  });

  it('无 token → 401 / 20001；service token → 403 / 30001', async () => {
    const anonymous = await app.inject({ method: 'GET', url: '/words/w_00000042' });
    expect(anonymous.statusCode).toBe(401);
    expect(anonymous.json()).toMatchObject({ code: 20001, data: null });

    const service = await app.inject({ method: 'GET', url: '/words/w_00000042', headers: bearer(SERVICE_TOKEN) });
    expect(service.statusCode).toBe(403);
    expect(service.json()).toMatchObject({ code: 30001, message: 'user token required' });
  });

  it('返回头带私有缓存头', async () => {
    const response = await app.inject({ method: 'GET', url: '/words/w_00000042', headers: bearer(USER_TOKEN) });
    expect(response.headers['cache-control']).toBe('private, max-age=60');
    expect(response.headers['content-type']).toContain('application/json');
  });
});

describe('GET /words/search', () => {
  it('词元精确命中优先于词形命中', async () => {
    const response = await app.inject({ method: 'GET', url: '/words/search?q=saw', headers: bearer(USER_TOKEN) });
    expect(response.statusCode).toBe(200);
    const body = response.json();
    expect(body.data.total).toBe(2);
    expect(body.data.items.map((item: { lemma: string }) => item.lemma)).toEqual(['saw', 'see']);
    expect(body.data.items[1]).toMatchObject({
      word_id: 'w_00001234',
      pos: 'v.',
      gloss_zh: '看见',
    });
  });

  it('前缀命中按词频排序', async () => {
    const response = await app.inject({ method: 'GET', url: '/words/search?q=rec', headers: bearer(USER_TOKEN) });
    const items = response.json().data.items;
    expect(items.map((item: { lemma: string }) => item.lemma)).toEqual(['record', 'recorder']);
  });

  it('分页：page_size 生效且 total 为命中总数', async () => {
    const response = await app.inject({
      method: 'GET',
      url: '/words/search?q=rec&page=2&page_size=1',
      headers: bearer(USER_TOKEN),
    });
    const body = response.json();
    expect(body.data.total).toBe(2);
    expect(body.data.items).toHaveLength(1);
    expect(body.data.items[0].lemma).toBe('recorder');
  });

  it('全角与首尾标点经归一化后仍命中', async () => {
    const response = await app.inject({
      method: 'GET',
      url: `/words/search?q=${encodeURIComponent('“Record.”')}`,
      headers: bearer(USER_TOKEN),
    });
    expect(response.statusCode).toBe(200);
    expect(response.json().data.items[0].lemma).toBe('record');
  });

  it('缺 q / page_size 越界 → 400 / 10001', async () => {
    const missing = await app.inject({ method: 'GET', url: '/words/search', headers: bearer(USER_TOKEN) });
    expect(missing.statusCode).toBe(400);
    expect(missing.json().code).toBe(10001);

    const tooLarge = await app.inject({
      method: 'GET',
      url: '/words/search?q=rec&page_size=101',
      headers: bearer(USER_TOKEN),
    });
    expect(tooLarge.statusCode).toBe(400);
    expect(tooLarge.json().code).toBe(10001);
  });
});

describe('探活', () => {
  it('healthz 不需要鉴权', async () => {
    const response = await app.inject({ method: 'GET', url: '/words/healthz' });
    expect(response.statusCode).toBe(200);
    expect(response.json().data.status).toBe('ok');
  });

  it('readyz 探到数据库', async () => {
    const response = await app.inject({ method: 'GET', url: '/words/readyz' });
    expect(response.statusCode).toBe(200);
    expect(response.json().data).toEqual({ status: 'ready', db: 'up' });
  });
});
