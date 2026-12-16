import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import type { FastifyInstance } from 'fastify';
import { buildApp } from '../../src/app.js';
import { makeBody } from '../unit/body.test.js';
import { FakeSrs, FakeWord, MemoryRepo, fakeVerifier, makeArticle, testConfig } from './fakes.js';

const AUTH = { authorization: 'Bearer good' };

function articleBody(): unknown {
  return makeBody([
    ['The', 'the', 'w_00000001'],
    ['dog', 'dog', 'w_00000002'],
    ['were', 'were', null],
    ['bravely', 'bravely', null],
  ]);
}

let app: FastifyInstance;
let repo: MemoryRepo;
let srs: FakeSrs;
let word: FakeWord;

async function setup(options: { srsFail?: boolean } = {}): Promise<void> {
  repo = new MemoryRepo();
  srs = new FakeSrs();
  word = new FakeWord();
  srs.failStates = options.srsFail ?? false;
  repo.articles = [makeArticle('a_000001', articleBody())];
  if (app) {
    await app.close();
  }
  app = buildApp({ config: testConfig, repo, srs, word, verifier: fakeVerifier() });
  await app.ready();
}

afterEach(async () => {
  if (app) {
    await app.close();
  }
});

describe('鉴权与信封', () => {
  beforeEach(() => setup());

  it('缺 token → 401 / 20001', async () => {
    const response = await app.inject({ method: 'GET', url: '/read/articles' });
    expect(response.statusCode).toBe(401);
    expect(response.json()).toMatchObject({ code: 20001, data: null });
  });

  it('service token 不能访问用户接口 → 403 / 30001', async () => {
    const response = await app.inject({
      method: 'GET',
      url: '/read/articles',
      headers: { authorization: 'Bearer service' },
    });
    expect(response.statusCode).toBe(403);
    expect(response.json().code).toBe(30001);
  });

  it('合法请求返回 {code:0,message:ok,data}', async () => {
    const response = await app.inject({ method: 'GET', url: '/read/articles', headers: AUTH });
    expect(response.statusCode).toBe(200);
    expect(response.json()).toMatchObject({ code: 0, message: 'ok' });
  });

  it('未知路由 404 信封', async () => {
    const response = await app.inject({ method: 'GET', url: '/read/nope', headers: AUTH });
    expect(response.statusCode).toBe(404);
    expect(response.json().code).toBe(40401);
  });

  it('healthz / readyz 不需要鉴权', async () => {
    expect((await app.inject({ method: 'GET', url: '/healthz' })).statusCode).toBe(200);
    const ready = await app.inject({ method: 'GET', url: '/readyz' });
    expect(ready.statusCode).toBe(200);
    expect(ready.json().data).toEqual({ status: 'ready', db: 'up' });
  });
});

describe('GET /read/articles', () => {
  beforeEach(() => setup());

  it('返回列表、分子分母、可解释计数与缓存块', async () => {
    srs.states.set('42:w_00000001', { last_result: 'good' });
    srs.states.set('42:w_00000002', { last_result: 'good' });
    const response = await app.inject({ method: 'GET', url: '/read/articles', headers: AUTH });
    const data = response.json().data;
    expect(data.total).toBe(1);
    expect(data.page).toBe(1);
    expect(data.page_size).toBe(20);
    expect(data.cache).toEqual({ degraded: false, computed_at: expect.any(String) });
    expect(data.items[0]).toMatchObject({
      article_uid: 'a_000001',
      distinct_lemma_count: 4,
      new_word_count: 2,
      new_word_rate: 0.5,
      readability: 'hard',
      in_comfort_band: false,
      has_canvas: false,
    });
  });

  it('level 过滤与非法 level', async () => {
    repo.articles.push(makeArticle('a_000002', articleBody(), { level: 'easy' }));
    const ok = await app.inject({ method: 'GET', url: '/read/articles?level=easy', headers: AUTH });
    expect(ok.json().data.items.map((item: { article_uid: string }) => item.article_uid)).toEqual(['a_000002']);

    const bad = await app.inject({ method: 'GET', url: '/read/articles?level=trivial', headers: AUTH });
    expect(bad.statusCode).toBe(400);
    expect(bad.json().code).toBe(10001);
  });

  it('has_canvas 反映当前用户已有画布', async () => {
    await app.inject({
      method: 'PUT',
      url: '/read/articles/a_000001/canvas',
      headers: AUTH,
      payload: { base_version: 0, annotations: { version: 1, items: [] }, view_state: {} },
    });
    const response = await app.inject({ method: 'GET', url: '/read/articles', headers: AUTH });
    expect(response.json().data.items[0].has_canvas).toBe(true);
  });

  it('srs 不可用 → degraded=true 且按全生词上界给 rate=1', async () => {
    await setup({ srsFail: true });
    const response = await app.inject({ method: 'GET', url: '/read/articles', headers: AUTH });
    const data = response.json().data;
    expect(data.cache.degraded).toBe(true);
    expect(data.items[0].new_word_rate).toBe(1);
  });
});

describe('GET /read/articles/:uid', () => {
  beforeEach(() => setup());

  it('详情原样透传 body，无画布时版本 0', async () => {
    const response = await app.inject({ method: 'GET', url: '/read/articles/a_000001', headers: AUTH });
    const data = response.json().data;
    expect(data.article_uid).toBe('a_000001');
    expect(data.body).toEqual(articleBody());
    expect(data.canvas_version).toBe(0);
    expect(data.canvas_updated_at).toBeNull();
  });

  it('不存在 → 404 / 40401；格式非法 → 400 / 10001', async () => {
    const missing = await app.inject({ method: 'GET', url: '/read/articles/a_999999', headers: AUTH });
    expect(missing.statusCode).toBe(404);
    expect(missing.json().code).toBe(40401);

    const bad = await app.inject({ method: 'GET', url: '/read/articles/not-a-uid', headers: AUTH });
    expect(bad.statusCode).toBe(400);
    expect(bad.json().code).toBe(10001);
  });
});

describe('GET /read/articles/:uid/report', () => {
  beforeEach(() => setup());

  it('生词预览按出现次数降序、带上词简版与预计时长', async () => {
    word.words.set('w_00000002', {
      word_id: 'w_00000002',
      lemma: 'dog',
      phonetic_uk: '/dɒɡ/',
      phonetic_us: '/dɔːɡ/',
      pos: 'n.',
      gloss_zh: '狗',
    });
    srs.states.set('42:w_00000001', { last_result: 'good' });
    const response = await app.inject({ method: 'GET', url: '/read/articles/a_000001/report', headers: AUTH });
    const data = response.json().data;
    expect(data).toMatchObject({
      distinct_lemma_count: 4,
      new_word_count: 3,
      new_word_rate: 0.75,
      estimated_minutes: 1,
      preview_limit: 24,
      degraded: false,
      preview_truncated: false,
      preview_degraded: false,
    });
    // OOV（were/bravely）没有 word_uid，不进 preview；dog 是 unknown_state 且有词条
    expect(data.preview).toHaveLength(1);
    expect(data.preview[0]).toMatchObject({ word_id: 'w_00000002', lemma: 'dog', occurrences: 1, gloss_zh: '狗' });
  });

  it('srs 不可用 → degraded + degraded_reason', async () => {
    await setup({ srsFail: true });
    const response = await app.inject({ method: 'GET', url: '/read/articles/a_000001/report', headers: AUTH });
    expect(response.json().data).toMatchObject({
      degraded: true,
      degraded_reason: 'srs_unavailable',
      new_word_rate: 1,
    });
  });

  it('word 不可用 → preview_degraded=true，rate 不受影响', async () => {
    word.failBatch = true;
    srs.states.set('42:w_00000002', { last_result: 'good' });
    const response = await app.inject({ method: 'GET', url: '/read/articles/a_000001/report', headers: AUTH });
    const data = response.json().data;
    expect(data.preview_degraded).toBe(true);
    expect(data.preview).toEqual([]);
    expect(data.degraded).toBe(false);
    expect(data.new_word_rate).toBe(0.75);
  });
});

describe('GET /read/articles/:uid/new-word-rate', () => {
  beforeEach(() => setup());

  it('返回三项可解释计数与 computed_at', async () => {
    srs.states.set('42:w_00000001', { last_result: 'good' });
    srs.states.set('42:w_00000002', { last_result: 'again' });
    const response = await app.inject({ method: 'GET', url: '/read/articles/a_000001/new-word-rate', headers: AUTH });
    expect(response.json().data).toMatchObject({
      article_uid: 'a_000001',
      distinct_lemma_count: 4,
      new_word_count: 3,
      new_word_rate: 0.75,
      oov_lemma_count: 2,
      unknown_state_lemma_count: 0,
      failed_lemma_count: 1,
      degraded: false,
    });
  });
});

describe('画布', () => {
  beforeEach(() => setup());

  it('GET 空画布 → version 0 + 空标注', async () => {
    const response = await app.inject({ method: 'GET', url: '/read/articles/a_000001/canvas', headers: AUTH });
    expect(response.json().data).toEqual({
      canvas_version: 0,
      annotations: { version: 1, items: [] },
      view_state: {},
      updated_at: null,
    });
  });

  it('PUT base_version=0 创建 v1；再 PUT base=1 变 v2', async () => {
    const payload = { base_version: 0, annotations: { version: 1, items: [] }, view_state: { zoom: 1.5 } };
    const first = await app.inject({ method: 'PUT', url: '/read/articles/a_000001/canvas', headers: AUTH, payload });
    expect(first.statusCode).toBe(200);
    expect(first.json().data.canvas_version).toBe(1);

    const second = await app.inject({
      method: 'PUT',
      url: '/read/articles/a_000001/canvas',
      headers: AUTH,
      payload: { ...payload, base_version: 1 },
    });
    expect(second.json().data.canvas_version).toBe(2);
  });

  it('过期 base_version → 409 / 40901，返回最新状态', async () => {
    const payload = { base_version: 0, annotations: { version: 1, items: [] }, view_state: {} };
    await app.inject({ method: 'PUT', url: '/read/articles/a_000001/canvas', headers: AUTH, payload });
    const conflict = await app.inject({ method: 'PUT', url: '/read/articles/a_000001/canvas', headers: AUTH, payload });
    expect(conflict.statusCode).toBe(409);
    const body = conflict.json();
    expect(body.code).toBe(40901);
    expect(body.data).toMatchObject({ canvas_version: 1, annotations: { version: 1, items: [] } });
  });

  it('标注越界 → 400 / 10001，不写库', async () => {
    const payload = {
      base_version: 0,
      annotations: {
        version: 1,
        items: [
          { id: 'an_1', type: 'highlight', color: 'yellow', range: { para_idx: 0, sentence_idx: 0, char_start: 0, char_end: 999 } },
        ],
      },
      view_state: {},
    };
    const response = await app.inject({ method: 'PUT', url: '/read/articles/a_000001/canvas', headers: AUTH, payload });
    expect(response.statusCode).toBe(400);
    expect(response.json().code).toBe(10001);
    expect(repo.canvases.size).toBe(0);
  });
});

describe('划词 lookup', () => {
  beforeEach(() => setup());

  it('命中词库 → word 简版 + matched；found=true', async () => {
    word.normalizeMap.set('bravely', {
      form: 'bravely',
      best: { word_id: 'w_00005324', lemma: 'brave', hit: 'form', form_type: 'adv' },
      ambiguous: false,
      truncated: false,
      matched: [{ word_id: 'w_00005324', lemma: 'brave', hit: 'form', form_type: 'adv', freq_band: 'B1', freq_rank: 2048, is_lemma: false }],
    });
    word.words.set('w_00005324', {
      word_id: 'w_00005324',
      lemma: 'brave',
      phonetic_uk: '/breɪv/',
      phonetic_us: '/breɪv/',
      pos: 'adj.',
      gloss_zh: '勇敢的',
    });
    const response = await app.inject({
      method: 'POST',
      url: '/read/articles/a_000001/lookup',
      headers: AUTH,
      payload: { form: 'bravely' },
    });
    expect(response.json().data).toMatchObject({
      form: 'bravely',
      found: true,
      ambiguous: false,
      word: { word_id: 'w_00005324', gloss_zh: '勇敢的' },
    });
    expect(response.json().data.matched).toHaveLength(1);
  });

  it('词库没有 → 200 + found=false，不 404', async () => {
    const response = await app.inject({
      method: 'POST',
      url: '/read/articles/a_000001/lookup',
      headers: AUTH,
      payload: { form: 'zzzz' },
    });
    expect(response.statusCode).toBe(200);
    expect(response.json().data).toMatchObject({ found: false, word: null });
  });

  it('空 form → 400 / 10001；文章不存在 → 404', async () => {
    const empty = await app.inject({
      method: 'POST',
      url: '/read/articles/a_000001/lookup',
      headers: AUTH,
      payload: { form: '   ' },
    });
    expect(empty.statusCode).toBe(400);

    const missing = await app.inject({
      method: 'POST',
      url: '/read/articles/a_999999/lookup',
      headers: AUTH,
      payload: { form: 'dog' },
    });
    expect(missing.statusCode).toBe(404);
  });
});

describe('生词本 notebook', () => {
  beforeEach(() => setup());

  it('部分失败不整体失败：failed[] + succeeded', async () => {
    srs.notebookFails.add('w_00000002');
    const response = await app.inject({
      method: 'POST',
      url: '/read/articles/a_000001/notebook',
      headers: AUTH,
      payload: { word_ids: ['w_00000001', 'w_00000002'] },
    });
    expect(response.statusCode).toBe(200);
    expect(response.json().data).toMatchObject({
      added: ['w_00000001'],
      failed: [{ word_id: 'w_00000002', code: 90003 }],
      total: 2,
      succeeded: 1,
    });
  });

  it('超过 20 个 → 400 / 10002；非法 word_id → 400 / 10001；重复 id 去重', async () => {
    const tooMany = await app.inject({
      method: 'POST',
      url: '/read/articles/a_000001/notebook',
      headers: AUTH,
      payload: { word_ids: Array.from({ length: 21 }, (_, index) => `w_${String(index + 1).padStart(8, '0')}`) },
    });
    expect(tooMany.json().code).toBe(10002);

    const invalid = await app.inject({
      method: 'POST',
      url: '/read/articles/a_000001/notebook',
      headers: AUTH,
      payload: { word_ids: ['42'] },
    });
    expect(invalid.json().code).toBe(10001);

    const deduped = await app.inject({
      method: 'POST',
      url: '/read/articles/a_000001/notebook',
      headers: AUTH,
      payload: { word_ids: ['w_00000001', 'w_00000001'] },
    });
    expect(deduped.json().data).toMatchObject({ total: 1, succeeded: 1 });
    expect(srs.notebookAuth).toEqual(['Bearer good']);
  });
});
