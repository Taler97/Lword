import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import type { FastifyInstance } from 'fastify';
import { buildApp } from '../../src/app.js';
import { NARROW_SERVICE_TOKEN, SERVICE_TOKEN, USER_TOKEN, bearer, fakeVerifier } from '../helpers/auth.js';
import { testConfig } from '../helpers/config.js';
import { FIXTURE_WORDS, FakeWordRepository } from '../helpers/fake-repo.js';

let app: FastifyInstance;

beforeAll(async () => {
  const built = await buildApp({
    config: testConfig(),
    repo: new FakeWordRepository(),
    verifier: fakeVerifier(),
  });
  app = built.app;
});

afterAll(async () => {
  await app.close();
});

const normalizeUrl = (form: string) => `/words/internal/normalize?form=${encodeURIComponent(form)}`;

describe('鉴权边界', () => {
  it('user token 打内部接口 → 403', async () => {
    const response = await app.inject({
      method: 'GET',
      url: '/words/internal/by-lemma/record',
      headers: bearer(USER_TOKEN),
    });
    expect(response.statusCode).toBe(403);
    expect(response.json()).toMatchObject({ code: 30001, message: 'service token required' });
  });

  it('scope 不足的 service token → 403', async () => {
    const response = await app.inject({
      method: 'GET',
      url: normalizeUrl('saw'),
      headers: bearer(NARROW_SERVICE_TOKEN),
    });
    expect(response.statusCode).toBe(403);
    expect(response.json()).toMatchObject({ code: 30001, message: 'missing scope word:internal:read' });
  });

  it('无 token → 401', async () => {
    const response = await app.inject({ method: 'GET', url: '/words/internal/by-lemma/record' });
    expect(response.statusCode).toBe(401);
    expect(response.json().code).toBe(20001);
  });
});

describe('GET /words/internal/by-lemma/:lemma', () => {
  it('命中词元，大小写与标点归一化', async () => {
    const response = await app.inject({
      method: 'GET',
      url: '/words/internal/by-lemma/%E2%80%9CRecord.%E2%80%9D',
      headers: bearer(SERVICE_TOKEN),
    });
    expect(response.statusCode).toBe(200);
    expect(response.json().data).toEqual({
      word_id: 'w_00000042',
      lemma: 'record',
      entry_type: 'word',
    });
  });

  it('未知词元 → 404 / 40401', async () => {
    const response = await app.inject({
      method: 'GET',
      url: '/words/internal/by-lemma/zzzz',
      headers: bearer(SERVICE_TOKEN),
    });
    expect(response.statusCode).toBe(404);
    expect(response.json()).toMatchObject({ code: 40401, message: 'lemma not found' });
  });
});

describe('GET /words/internal/normalize', () => {
  it('见 vs 锯：词频高的变形胜出，不报歧义', async () => {
    const response = await app.inject({ method: 'GET', url: normalizeUrl('saw'), headers: bearer(SERVICE_TOKEN) });
    expect(response.statusCode).toBe(200);
    const data = response.json().data;
    expect(data.best).toEqual({
      word_id: 'w_00001234',
      lemma: 'see',
      hit: 'form',
      form_type: 'past',
    });
    // 设计稿 §2.6：前两条 freq_band 相同（1 vs 2）才 ambiguous
    expect(data.ambiguous).toBe(false);
    expect(data.truncated).toBe(false);
    expect(data.matched).toEqual([
      {
        word_id: 'w_00001234',
        lemma: 'see',
        hit: 'form',
        form_type: 'past',
        freq_band: 1,
        freq_rank: 120,
        is_lemma: false,
      },
      {
        word_id: 'w_00005678',
        lemma: 'saw',
        hit: 'lemma',
        form_type: 'lemma',
        freq_band: 2,
        freq_rank: 4100,
        is_lemma: true,
      },
    ]);
  });

  it('left：leave 的过去式与其自身同频段 → ambiguous=true，best 取词频更高的 leave', async () => {
    const response = await app.inject({ method: 'GET', url: normalizeUrl('left'), headers: bearer(SERVICE_TOKEN) });
    const data = response.json().data;
    expect(data.ambiguous).toBe(true);
    expect(data.best.word_id).toBe('w_00000777');
    expect(data.best.lemma).toBe('leave');
    expect(data.best.hit).toBe('form');
    expect(data.matched.map((item: { lemma: string }) => item.lemma)).toEqual(['leave', 'left']);
  });

  it('未命中返回 200 + 空结果（不报错，便于调用方降级）', async () => {
    const response = await app.inject({ method: 'GET', url: normalizeUrl('zzzz'), headers: bearer(SERVICE_TOKEN) });
    expect(response.statusCode).toBe(200);
    expect(response.json().data).toEqual({ form: 'zzzz', best: null, ambiguous: false, truncated: false, matched: [] });
  });
});

describe('GET /words/internal/relations/:word_id', () => {
  it('按契约分组返回，含反方向 lookalike', async () => {
    const response = await app.inject({
      method: 'GET',
      url: '/words/internal/relations/w_00000401',
      headers: bearer(SERVICE_TOKEN),
    });
    expect(response.statusCode).toBe(200);
    const data = response.json().data;
    expect(data.synonyms).toEqual([]);
    expect(data.lookalikes.map((item: { lemma: string }) => item.lemma)).toEqual(['record']);
  });

  it('未知词条 → 404', async () => {
    const response = await app.inject({
      method: 'GET',
      url: '/words/internal/relations/w_99999999',
      headers: bearer(SERVICE_TOKEN),
    });
    expect(response.statusCode).toBe(404);
  });
});

describe('GET /words/internal/examples/:word_id', () => {
  it('与详情接口同构的分组', async () => {
    const response = await app.inject({
      method: 'GET',
      url: '/words/internal/examples/w_00000042',
      headers: bearer(SERVICE_TOKEN),
    });
    const data = response.json().data;
    // 设计稿 §2.5.3：与详情接口 examples 字段同构，不裹 word_id
    expect(Object.keys(data.by_sense)).toEqual(['1']);
    expect(data.word_level).toHaveLength(1);
  });
});

describe('POST /words/internal/batch', () => {
  it('按请求顺序返回，去重，missing 列出未命中的 id', async () => {
    const response = await app.inject({
      method: 'POST',
      url: '/words/internal/batch',
      headers: bearer(SERVICE_TOKEN),
      payload: { word_ids: ['w_00001234', 'w_00000042', 'w_00001234', 'w_99999999'] },
    });
    expect(response.statusCode).toBe(200);
    const data = response.json().data;
    expect(data.items.map((item: { word_id: string }) => item.word_id)).toEqual(['w_00001234', 'w_00000042']);
    expect(data.items[0]).toMatchObject({ lemma: 'see', pos: 'v.', gloss_zh: '看见' });
    expect(data.items[0]).toMatchObject({ freq_band: 1, freq_rank: 120 });
    expect(data.items[1]).toMatchObject({ freq_band: 1, freq_rank: 812 });
    expect(data.missing).toEqual(['w_99999999']);
  });

  it('空数组与超过 100 条 → 400 / 10002', async () => {
    const empty = await app.inject({
      method: 'POST',
      url: '/words/internal/batch',
      headers: bearer(SERVICE_TOKEN),
      payload: { word_ids: [] },
    });
    expect(empty.statusCode).toBe(400);
    expect(empty.json()).toMatchObject({ code: 10002, data: null });

    const tooMany = await app.inject({
      method: 'POST',
      url: '/words/internal/batch',
      headers: bearer(SERVICE_TOKEN),
      payload: { word_ids: Array.from({ length: 101 }, (_, index) => `w_${String(index).padStart(8, '0')}`) },
    });
    expect(tooMany.statusCode).toBe(400);
    expect(tooMany.json().code).toBe(10002);
  });

  it('word_ids 元素格式非法 → 400 / 10001', async () => {
    const response = await app.inject({
      method: 'POST',
      url: '/words/internal/batch',
      headers: bearer(SERVICE_TOKEN),
      payload: { word_ids: ['w_00000042', 'not-a-word-id'] },
    });
    expect(response.statusCode).toBe(400);
    expect(response.json().code).toBe(10001);
  });

  it('缺少 body → 400 / 10001', async () => {
    const response = await app.inject({
      method: 'POST',
      url: '/words/internal/batch',
      headers: bearer(SERVICE_TOKEN),
    });
    expect(response.statusCode).toBe(400);
    expect(response.json().code).toBe(10001);
  });
});

describe('POST /words/internal/freq-bands', () => {
  const url = '/words/internal/freq-bands';

  it('无 token → 401；user token 或 scope 不足 → 403', async () => {
    const anonymous = await app.inject({ method: 'POST', url, payload: { word_ids: ['w_00000042'] } });
    expect(anonymous.statusCode).toBe(401);
    expect(anonymous.json().code).toBe(20001);

    for (const token of [USER_TOKEN, NARROW_SERVICE_TOKEN]) {
      const denied = await app.inject({
        method: 'POST',
        url,
        headers: bearer(token),
        payload: { word_ids: ['w_00000042'] },
      });
      expect(denied.statusCode).toBe(403);
      expect(denied.json().code).toBe(30001);
    }
  });

  it('按首次出现顺序返回，去重、missing，item 只有 word_id 与 freq_band', async () => {
    const response = await app.inject({
      method: 'POST',
      url,
      headers: bearer(SERVICE_TOKEN),
      payload: { word_ids: ['w_00001234', 'w_00000042', 'w_00000091', 'w_00001234', 'w_99999999', 'w_00000042'] },
    });
    expect(response.statusCode).toBe(200);
    const body = response.json();
    expect(body).toEqual({
      code: 0,
      message: 'ok',
      data: {
        items: [
          { word_id: 'w_00001234', freq_band: 1 },
          { word_id: 'w_00000042', freq_band: 1 },
          { word_id: 'w_00000091', freq_band: 2 },
        ],
        missing: ['w_99999999'],
      },
    });
    expect(response.body).not.toContain('lemma');
    expect(response.body).not.toContain('freq_rank');
    expect(response.body).not.toContain('senses');
  });

  it('freq_band=NULL 的现存词进 items（值为 null），不是 missing', async () => {
    const nullBand = { ...FIXTURE_WORDS[0], id: '4096', word_uid: 'w_00004096', lemma: 'nullband', freq_band: null };
    const built = await buildApp({
      config: testConfig(),
      repo: new FakeWordRepository([...FIXTURE_WORDS, nullBand]),
      verifier: fakeVerifier(),
    });
    try {
      const response = await built.app.inject({
        method: 'POST',
        url,
        headers: bearer(SERVICE_TOKEN),
        payload: { word_ids: ['w_00004096', 'w_99999999'] },
      });
      expect(response.statusCode).toBe(200);
      expect(response.json().data).toEqual({
        items: [{ word_id: 'w_00004096', freq_band: null }],
        missing: ['w_99999999'],
      });
    } finally {
      await built.app.close();
    }
  });

  it('边界：1 与 4096 个唯一 ID 接受，空或 4097 个 → 400 / 10002，重复不计数', async () => {
    const one = await app.inject({
      method: 'POST',
      url,
      headers: bearer(SERVICE_TOKEN),
      payload: { word_ids: ['w_00000042'] },
    });
    expect(one.statusCode).toBe(200);

    const ids = Array.from({ length: 4096 }, (_, index) => `w_${String(index).padStart(8, '0')}`);
    const maxPayload = JSON.stringify({ word_ids: ids });
    expect(Buffer.byteLength(maxPayload)).toBeLessThan(64 * 1024);
    const max = await app.inject({
      method: 'POST',
      url,
      headers: { ...bearer(SERVICE_TOKEN), 'content-type': 'application/json' },
      payload: maxPayload,
    });
    expect(max.statusCode).toBe(200);
    expect(max.json().data.items.length + max.json().data.missing.length).toBe(4096);

    const tooMany = await app.inject({
      method: 'POST',
      url,
      headers: bearer(SERVICE_TOKEN),
      payload: { word_ids: [...ids, 'w_00004096'] },
    });
    expect(tooMany.statusCode).toBe(400);
    expect(tooMany.json()).toMatchObject({ code: 10002, data: null });

    const empty = await app.inject({
      method: 'POST',
      url,
      headers: bearer(SERVICE_TOKEN),
      payload: { word_ids: [] },
    });
    expect(empty.statusCode).toBe(400);
    expect(empty.json().code).toBe(10002);

    const repeated = await app.inject({
      method: 'POST',
      url,
      headers: bearer(SERVICE_TOKEN),
      payload: { word_ids: Array.from({ length: 4097 }, () => 'w_00000042') },
    });
    expect(repeated.statusCode).toBe(200);
    expect(repeated.json().data.items).toEqual([{ word_id: 'w_00000042', freq_band: 1 }]);
  });

  it('schema 非法、word_ids 元素格式非法或缺少 body → 400 / 10001', async () => {
    for (const payload of [{}, { word_ids: 'w_00000042' }, { word_ids: [1] }, { word_ids: null }]) {
      const response = await app.inject({ method: 'POST', url, headers: bearer(SERVICE_TOKEN), payload });
      expect(response.statusCode).toBe(400);
      expect(response.json().code).toBe(10001);
    }
    const badId = await app.inject({
      method: 'POST',
      url,
      headers: bearer(SERVICE_TOKEN),
      payload: { word_ids: ['w_00000042', 'not-a-word-id'] },
    });
    expect(badId.statusCode).toBe(400);
    expect(badId.json().code).toBe(10001);
    const noBody = await app.inject({ method: 'POST', url, headers: bearer(SERVICE_TOKEN) });
    expect(noBody.statusCode).toBe(400);
    expect(noBody.json().code).toBe(10001);
  });

  it('非法 JSON → 与其它内部接口相同的统一信封', async () => {
    const response = await app.inject({
      method: 'POST',
      url,
      headers: { ...bearer(SERVICE_TOKEN), 'content-type': 'application/json' },
      payload: '{"word_ids":[',
    });
    expect(response.statusCode).toBe(400);
    expect(response.json()).toEqual({ code: 10001, message: '请求体不是合法的 JSON', data: null });
  });
});

describe('请求体解析错误 → 统一信封', () => {
  it('非法 JSON → 400 / 10001，固定文案且不泄露解析器原文', async () => {
    const response = await app.inject({
      method: 'POST',
      url: '/words/internal/batch',
      headers: { ...bearer(SERVICE_TOKEN), 'content-type': 'application/json' },
      payload: '{"word_ids":[',
    });

    expect(response.statusCode).not.toBe(500);
    expect(response.statusCode).toBe(400);
    expect(response.json()).toEqual({ code: 10001, message: '请求体不是合法的 JSON', data: null });
    expect(response.body).not.toContain('Body is not valid JSON');
    expect(response.body).not.toContain('Unexpected end');
  });

  it('空 JSON body → 400 / 10001，固定文案', async () => {
    const response = await app.inject({
      method: 'POST',
      url: '/words/internal/batch',
      headers: { ...bearer(SERVICE_TOKEN), 'content-type': 'application/json', 'content-length': '0' },
    });

    expect(response.statusCode).not.toBe(500);
    expect(response.statusCode).toBe(400);
    expect(response.json()).toEqual({ code: 10001, message: '请求体为空', data: null });
    expect(response.body).not.toContain('Body cannot be empty');
  });

  it('非法 Content-Length → 400 / 10001，固定文案', async () => {
    const payload = JSON.stringify({ word_ids: ['w_00000042'] });
    const response = await app.inject({
      method: 'POST',
      url: '/words/internal/batch',
      headers: {
        ...bearer(SERVICE_TOKEN),
        'content-type': 'application/json',
        'content-length': '1',
      },
      payload,
    });

    expect(response.statusCode).not.toBe(500);
    expect(response.statusCode).toBe(400);
    expect(response.json()).toEqual({ code: 10001, message: '请求体长度非法', data: null });
    expect(response.body).not.toContain('Content-Length');
  });

  it('超过 bodyLimit 的 payload → 413 / 10002，固定文案', async () => {
    const response = await app.inject({
      method: 'POST',
      url: '/words/internal/batch',
      headers: { ...bearer(SERVICE_TOKEN), 'content-type': 'application/json' },
      payload: 'x'.repeat(64 * 1024 + 1),
    });

    expect(response.statusCode).not.toBe(500);
    expect(response.statusCode).toBe(413);
    expect(response.json()).toEqual({ code: 10002, message: '请求体过大', data: null });
    expect(response.body).not.toContain('Request body is too large');
  });
});
