import { afterEach, describe, expect, it, vi } from 'vitest';
import type { FastifyInstance } from 'fastify';
import { buildApp } from '../../src/app.js';
import {
  overlaps,
  parseGrammarAnchor,
  sha256Hex,
  type GrammarAnchor,
  type GrammarResult,
  type GrammarStoredItem,
} from '../../src/domain/grammar.js';
import {
  GRAMMAR_PARSER,
  buildGrammarCorrectionMessages,
  buildGrammarMessages,
  type GrammarMessage,
} from '../../src/domain/grammar-version.js';
import {
  GrammarArticleMissingError,
  type DeleteGrammarInput,
  type GrammarCacheKey,
  type GrammarRepository,
  type ReplaceGrammarInput,
} from '../../src/query/grammar-repository.js';
import type { GrammarGenerator } from '../../src/clients/grammar.js';
import { FakeSrs, FakeWord, MemoryRepo, fakeVerifier, makeArticle, testConfig } from './fakes.js';

const AUTH = { authorization: 'Bearer good' };
const BASE = '/read/articles/a_000001/grammar';
const pos = (para: number, sentence: number, offset: number) => ({
  para_idx: para,
  sentence_idx: sentence,
  offset,
});

function articleBody(): unknown {
  return {
    version: 1,
    paragraphs: [
      {
        sentences: [
          { text: 'The dog runs fast. ', tokens: [] },
          { text: 'It is happy.', tokens: [] },
          { text: ' Really.', tokens: [] },
        ],
      },
      { sentences: [{ text: 'A cat sleeps.', tokens: [] }] },
    ],
  };
}

const wholeParagraphText = 'The dog runs fast. It is happy. Really.';
const wholeParagraphAnchor: GrammarAnchor = { start: pos(0, 0, 0), end: pos(0, 2, 8) };
const VALID_OUTPUT: GrammarResult = {
  translation_zh: '  狗跑得快。 ',
  structure: {
    trunk: [
      { start: 0, end: 17 },
      { start: 19, end: 30 },
      { start: 32, end: 38 },
    ],
    predicates: [
      { start: 8, end: 12 },
      { start: 22, end: 24 },
    ],
    modifiers: [],
  },
};
const NORMALIZED_OUTPUT: GrammarResult = {
  translation_zh: '狗跑得快。',
  structure: VALID_OUTPUT.structure,
};
const INVALID_TRUNK_OUTPUT = {
  ...VALID_OUTPUT,
  translation_zh: '狗跑得快。',
  structure: { ...VALID_OUTPUT.structure, trunk: [] },
};

class MemoryGrammarRepository implements GrammarRepository {
  cache = new Map<string, unknown>();
  items = new Map<string, GrammarStoredItem[]>();
  putCacheCalls = 0;
  replaceCalls = 0;
  deleteCalls = 0;

  constructor(private readonly bodyFor: (articleId: string) => unknown | undefined) {}

  private itemKey(userId: bigint, articleId: string): string {
    return `${userId}:${articleId}`;
  }

  async getCache(key: GrammarCacheKey): Promise<unknown | null> {
    return this.cache.get(`${key.parserVersion}:${key.textHash}`) ?? null;
  }

  async putCache(key: GrammarCacheKey, resultJson: GrammarResult): Promise<void> {
    this.putCacheCalls += 1;
    this.cache.set(
      `${key.parserVersion}:${key.textHash}`,
      JSON.parse(JSON.stringify(resultJson)) as unknown,
    );
  }

  async listItems(userId: bigint, articleId: string): Promise<GrammarStoredItem[]> {
    return [...(this.items.get(this.itemKey(userId, articleId)) ?? [])];
  }

  async replaceOverlapping(
    input: ReplaceGrammarInput,
  ): Promise<{ bodyJson: unknown; rows: GrammarStoredItem[] }> {
    this.replaceCalls += 1;
    const bodyJson = this.bodyFor(input.articleId);
    if (bodyJson === undefined) {
      throw new GrammarArticleMissingError();
    }
    input.verifyBody(bodyJson);
    const key = this.itemKey(input.userId, input.articleId);
    const old = this.items.get(key) ?? [];
    const kept = old.filter((row) => {
      const anchor = parseGrammarAnchor(row.anchor);
      return anchor === null || !overlaps(anchor, input.anchor);
    });
    kept.push({
      item_id: input.itemId,
      anchor: input.anchor,
      text_hash: input.textHash,
      parser_version: input.parserVersion,
      result_json: input.resultJson,
    });
    this.items.set(key, kept);
    return { bodyJson, rows: [...kept] };
  }

  async deleteItem(input: DeleteGrammarInput): Promise<GrammarStoredItem[]> {
    this.deleteCalls += 1;
    const key = this.itemKey(input.userId, input.articleId);
    const kept = (this.items.get(key) ?? []).filter((row) => row.item_id !== input.itemId);
    this.items.set(key, kept);
    return [...kept];
  }
}

class FakeGrammarGenerator implements GrammarGenerator {
  calls: Array<{ messages: GrammarMessage[]; signal: AbortSignal }> = [];
  output: unknown = VALID_OUTPUT;
  outputs: unknown[] = [];
  behavior: 'ok' | 'throw' | 'hang' = 'ok';
  onGenerate: ((messages: GrammarMessage[]) => void) | null = null;
  delayMs = 0;

  async generate(messages: GrammarMessage[], options: { signal: AbortSignal }): Promise<string> {
    this.calls.push({
      messages: messages.map((message) => ({ ...message })),
      signal: options.signal,
    });
    this.onGenerate?.(messages);
    if (this.delayMs > 0) {
      await new Promise<void>((resolve) => setTimeout(resolve, this.delayMs));
    }
    if (this.behavior === 'throw') {
      throw new Error('upstream down (must not leak to client)');
    }
    if (this.behavior === 'hang') {
      return new Promise<string>(() => undefined);
    }
    const output = this.outputs.length > 0 ? this.outputs.shift() : this.output;
    return typeof output === 'string' ? output : JSON.stringify(output);
  }
}

let app: FastifyInstance;
let repo: MemoryRepo;
let grammar: MemoryGrammarRepository;
let generator: FakeGrammarGenerator;

async function setup(configOverrides: Partial<typeof testConfig> = {}): Promise<void> {
  repo = new MemoryRepo();
  repo.articles = [makeArticle('a_000001', articleBody())];
  grammar = new MemoryGrammarRepository((articleId) =>
    repo.articles.find((article) => article.id === articleId)?.body_json,
  );
  generator = new FakeGrammarGenerator();
  app = buildApp({
    config: { ...testConfig, ...configOverrides },
    repo,
    srs: new FakeSrs(),
    word: new FakeWord(),
    grammarRepo: grammar,
    grammarGenerator: generator,
    verifier: fakeVerifier(),
  });
  await app.ready();
}

afterEach(async () => {
  if (app) {
    await app.close();
  }
});

function parsePayload(
  overrides: Record<string, unknown> = {},
): Record<string, unknown> {
  return {
    text: wholeParagraphText,
    anchor: wholeParagraphAnchor,
    ...overrides,
  };
}

describe('grammar API GET / auth', () => {
  it('缺 token → 401 / 20001；GET 空层不调模型也不写库', async () => {
    await setup();
    const unauthorized = await app.inject({ method: 'GET', url: BASE });
    expect(unauthorized.statusCode).toBe(401);
    expect(unauthorized.json()).toMatchObject({ code: 20001, data: null });

    const response = await app.inject({ method: 'GET', url: BASE, headers: AUTH });
    expect(response.statusCode).toBe(200);
    expect(response.json()).toEqual({
      code: 0,
      message: 'ok',
      data: {
        version: 1,
        parser_version: GRAMMAR_PARSER.parserVersion,
        items: [],
        stale_item_count: 0,
      },
    });
    expect(generator.calls).toHaveLength(0);
    expect(grammar.putCacheCalls).toBe(0);
  });

  it('文章不存在 → 404，使用统一信封', async () => {
    await setup();
    const response = await app.inject({
      method: 'GET',
      url: '/read/articles/a_999999/grammar',
      headers: AUTH,
    });
    expect(response.statusCode).toBe(404);
    expect(response.json()).toMatchObject({ code: 40401, data: null });
  });

  it('文章 UID 格式不合法 → 400 / 10001', async () => {
    await setup();
    const response = await app.inject({
      method: 'GET',
      url: '/read/articles/not-an-article/grammar',
      headers: AUTH,
    });
    expect(response.statusCode).toBe(400);
    expect(response.json()).toMatchObject({ code: 10001, data: null });
  });
});

describe('grammar POST parse', () => {
  it('合法请求：调一次模型、写 cache、整层返回规范化结果', async () => {
    await setup();
    const response = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: parsePayload(),
    });
    expect(response.statusCode).toBe(200);
    const data = response.json().data;
    expect(data).toMatchObject({
      version: 1,
      parser_version: GRAMMAR_PARSER.parserVersion,
      stale_item_count: 0,
    });
    expect(data.items).toHaveLength(1);
    expect(data.items[0]).toMatchObject({
      anchor: wholeParagraphAnchor,
      text_hash: sha256Hex(wholeParagraphText),
      parser_version: GRAMMAR_PARSER.parserVersion,
      translation_zh: NORMALIZED_OUTPUT.translation_zh,
      structure: NORMALIZED_OUTPUT.structure,
    });
    expect(data.items[0].item_id).toMatch(/^g_[0-9a-f]{32}$/);
    expect(generator.calls).toHaveLength(1);
    expect(generator.calls[0].messages).toEqual(buildGrammarMessages(wholeParagraphText));
    expect(generator.calls[0].signal).toBeInstanceOf(AbortSignal);
    expect(grammar.putCacheCalls).toBe(1);
    expect(grammar.replaceCalls).toBe(1);
  });

  it('同 text hit cache：不再调模型，替换旧相交项且只留一条', async () => {
    await setup();
    const first = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: parsePayload(),
    });
    const firstItem = first.json().data.items[0];
    const second = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: parsePayload(),
    });
    expect(second.statusCode).toBe(200);
    expect(generator.calls).toHaveLength(1);
    expect(grammar.putCacheCalls).toBe(1);
    expect(second.json().data.items).toHaveLength(1);
    expect(second.json().data.items[0].item_id).not.toBe(firstItem.item_id);
    expect(second.json().data.stale_item_count).toBe(0);
  });

  it('anchor 非法 / text 与 anchor 重建不一致 / 多余字段 → 400 / 10001，不调模型不写库', async () => {
    await setup();
    const payloads: Array<Record<string, unknown>> = [
      parsePayload({ anchor: { start: pos(0, 0, 0), end: pos(0, 0, 7) } }),
      parsePayload({ text: 'The dog runs fast.' }),
      parsePayload({ extra: true }),
      { text: wholeParagraphText },
      parsePayload({ anchor: { start: pos(0, 0, 0), end: pos(0, 0, 7), extra: 1 } }),
    ];
    for (const payload of payloads) {
      const response = await app.inject({
        method: 'POST',
        url: `${BASE}/parse`,
        headers: AUTH,
        payload,
      });
      expect(response.statusCode).toBe(400);
      expect(response.json()).toMatchObject({ code: 10001, data: null });
    }
    expect(generator.calls).toHaveLength(0);
    expect(grammar.putCacheCalls).toBe(0);
    expect(grammar.replaceCalls).toBe(0);
    expect(grammar.items.size).toBe(0);
  });

  it('输入超过 2000 UTF-16 码元 → 400 / 10002，不调模型不写库', async () => {
    await setup();
    const longText = 'a'.repeat(2001);
    repo.articles[0].body_json = {
      paragraphs: [{ sentences: [{ text: longText, tokens: [] }] }],
    };
    const response = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: {
        text: longText,
        anchor: { start: pos(0, 0, 0), end: pos(0, 0, 2001) },
      },
    });
    expect(response.statusCode).toBe(400);
    expect(response.json()).toMatchObject({ code: 10002, data: null });
    expect(generator.calls).toHaveLength(0);
    expect(grammar.putCacheCalls).toBe(0);
    expect(grammar.replaceCalls).toBe(0);
  });

  it('两次模型输出都不合法 → 502 / 90004；每次恰好两次调用，不写 cache 不写 L2', async () => {
    await setup();
    const invalidOutputs: unknown[] = [
      { translation_zh: 'x', labels: [] },
      { ...VALID_OUTPUT, translation_zh: '' },
      { ...VALID_OUTPUT, extra: true },
      INVALID_TRUNK_OUTPUT,
    ];
    for (const output of invalidOutputs) {
      generator.output = output;
      const before = generator.calls.length;
      const response = await app.inject({
        method: 'POST',
        url: `${BASE}/parse`,
        headers: AUTH,
        payload: parsePayload(),
      });
      expect(response.statusCode).toBe(502);
      expect(response.json()).toMatchObject({ code: 90004, data: null });
      expect(generator.calls).toHaveLength(before + 2);
      expect(generator.calls[before].messages).toEqual(buildGrammarMessages(wholeParagraphText));
      expect(generator.calls[before + 1].messages).toHaveLength(4);
    }
    expect(grammar.putCacheCalls).toBe(0);
    expect(grammar.replaceCalls).toBe(0);
    expect(grammar.items.size).toBe(0);
    expect(grammar.cache.size).toBe(0);
  });

  it('首次校验失败后恰好纠错一次：带 assistant 原文与校验错误，最终 200 且只缓存最终结果', async () => {
    await setup();
    const invalid = INVALID_TRUNK_OUTPUT;
    generator.outputs = [invalid, VALID_OUTPUT];
    const response = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: parsePayload(),
    });
    expect(response.statusCode).toBe(200);
    expect(generator.calls).toHaveLength(2);
    expect(generator.calls[0].messages).toEqual(buildGrammarMessages(wholeParagraphText));
    const retryMessages = generator.calls[1].messages;
    expect(retryMessages).toEqual(
      buildGrammarCorrectionMessages(
        wholeParagraphText,
        JSON.stringify(invalid),
        'structure.trunk must contain at least one span',
      ),
    );
    expect(retryMessages[2]).toEqual({ role: 'assistant', content: JSON.stringify(invalid) });
    expect(retryMessages[3].content).toContain('上一个回答未通过校验');
    expect(retryMessages[3].content).toContain('主语');
    expect(retryMessages[3].content).toContain('start/end 只能使用边界整数');
    expect(generator.calls[1].signal).toBe(generator.calls[0].signal);
    expect(grammar.putCacheCalls).toBe(1);
    expect(grammar.replaceCalls).toBe(1);
    expect(response.json().data.items).toHaveLength(1);
    expect(response.json().data.items[0].translation_zh).toBe('狗跑得快。');
  });

  it('首次输出不是合法 JSON：带回“不是合法 JSON”纠错一次，最终成功', async () => {
    await setup();
    const invalidContent = '这不是 JSON';
    generator.outputs = [invalidContent, VALID_OUTPUT];
    const response = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: parsePayload(),
    });
    expect(response.statusCode).toBe(200);
    expect(generator.calls).toHaveLength(2);
    expect(generator.calls[1].messages).toEqual(
      buildGrammarCorrectionMessages(wholeParagraphText, invalidContent, '不是合法 JSON'),
    );
    expect(grammar.putCacheCalls).toBe(1);
  });

  it('上游返回空 content 不触发纠错，直接 502 / 90004 且不写库', async () => {
    await setup();
    generator.outputs = ['   '];
    const response = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: parsePayload(),
    });
    expect(response.statusCode).toBe(502);
    expect(response.json()).toMatchObject({ code: 90004, data: null });
    expect(generator.calls).toHaveLength(1);
    expect(grammar.putCacheCalls).toBe(0);
    expect(grammar.replaceCalls).toBe(0);
  });

  it('上游失败 → 502 / 90004，不泄漏错误正文，不写库', async () => {
    await setup();
    generator.behavior = 'throw';
    const response = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: parsePayload(),
    });
    expect(response.statusCode).toBe(502);
    expect(response.json()).toMatchObject({ code: 90004, data: null });
    expect(response.body).not.toContain('upstream down');
    expect(generator.calls).toHaveLength(1);
    expect(grammar.replaceCalls).toBe(0);
  });

  it('模型超时 → 502 / 90004；即使生成器忽略 aborted signal 也能返回', async () => {
    await setup({ grammarLlmTimeoutMs: 80 });
    generator.behavior = 'hang';
    const startedAt = Date.now();
    const response = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: parsePayload(),
    });
    expect(Date.now() - startedAt).toBeLessThan(2000);
    expect(response.statusCode).toBe(502);
    expect(response.json()).toMatchObject({ code: 90004, data: null });
    expect(generator.calls).toHaveLength(1);
    expect(generator.calls[0].signal.aborted).toBe(true);
    expect(grammar.putCacheCalls).toBe(0);
    expect(grammar.replaceCalls).toBe(0);
  });

  it('纠错重试共享同一个 deadline：首次慢输出失败后，第二次不重置超时', async () => {
    await setup({ grammarLlmTimeoutMs: 800 });
    generator.outputs = [INVALID_TRUNK_OUTPUT, VALID_OUTPUT];
    generator.delayMs = 650;
    const startedAt = Date.now();
    const response = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: parsePayload(),
    });
    expect(response.statusCode).toBe(502);
    expect(response.json()).toMatchObject({ code: 90004, data: null });
    expect(Date.now() - startedAt).toBeLessThan(1200);
    expect(generator.calls).toHaveLength(2);
    expect(generator.calls[0].signal).toBe(generator.calls[1].signal);
    expect(generator.calls[0].signal.aborted).toBe(true);
    expect(grammar.putCacheCalls).toBe(0);
    expect(grammar.replaceCalls).toBe(0);
  });

  it('坏缓存按未命中处理：重新调用模型并用合法结果覆盖，不留下坏项', async () => {
    await setup();
    const key = `${GRAMMAR_PARSER.parserVersion}:${sha256Hex(wholeParagraphText)}`;
    grammar.cache.set(key, { translation_zh: '', structure: VALID_OUTPUT.structure });
    const response = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: parsePayload(),
    });
    expect(response.statusCode).toBe(200);
    expect(generator.calls).toHaveLength(1);
    expect(grammar.putCacheCalls).toBe(1);
    expect(grammar.cache.get(key)).toMatchObject({ translation_zh: '狗跑得快。' });
    expect(response.json().data.items).toHaveLength(1);
  });

  it('等待模型期间正文变化：事务内重新验证失败 → 400 / 10001，旧 L2 不变；cache 仍是合法文本结果', async () => {
    await setup();
    generator.onGenerate = () => {
      repo.articles[0].body_json = {
        paragraphs: [
          { sentences: [{ text: 'The cat runs fast. ', tokens: [] }] },
          { sentences: [{ text: 'It is happy.', tokens: [] }] },
          { sentences: [{ text: ' Really.', tokens: [] }] },
        ],
      };
    };
    const response = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: parsePayload(),
    });
    expect(response.statusCode).toBe(400);
    expect(response.json()).toMatchObject({ code: 10001, data: null });
    expect(grammar.putCacheCalls).toBe(1);
    expect(grammar.replaceCalls).toBe(1);
    expect(grammar.items.size).toBe(0);
  });
});

describe('grammar stale / DELETE', () => {
  it('GET 只回有效项，旧 parser 或 hash 不符的项计入 stale_item_count', async () => {
    await setup();
    const parsed = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: parsePayload(),
    });
    const valid = grammar.items.get('42:000001')![0];
    grammar.items.get('42:000001')!.push(
      {
        ...valid,
        item_id: 'g_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',
        anchor: { start: pos(0, 0, 0), end: pos(0, 0, 18) },
        parser_version: 'grammar-v0',
      },
      {
        ...valid,
        item_id: 'g_cccccccccccccccccccccccccccccccc',
        text_hash: '0'.repeat(64),
      },
    );
    expect(parsed.statusCode).toBe(200);
    const response = await app.inject({ method: 'GET', url: BASE, headers: AUTH });
    expect(response.statusCode).toBe(200);
    const data = response.json().data;
    expect(data.items).toHaveLength(1);
    expect(data.items[0].item_id).toBe(valid.item_id);
    expect(data.stale_item_count).toBe(2);
  });

  it('DELETE 返回删后整层，幂等；只删 user×article 的目标项，不碰 cache', async () => {
    await setup();
    const parsed = await app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: parsePayload(),
    });
    const itemId = parsed.json().data.items[0].item_id;
    const deleted = await app.inject({
      method: 'DELETE',
      url: `${BASE}/items/${itemId}`,
      headers: AUTH,
    });
    expect(deleted.statusCode).toBe(200);
    expect(deleted.json().data.items).toEqual([]);
    expect(deleted.json().data.stale_item_count).toBe(0);
    expect(grammar.cache.size).toBe(1);
    expect(grammar.putCacheCalls).toBe(1);
    expect(generator.calls).toHaveLength(1);

    const again = await app.inject({
      method: 'DELETE',
      url: `${BASE}/items/${itemId}`,
      headers: AUTH,
    });
    expect(again.statusCode).toBe(200);
    expect(again.json().data.items).toEqual([]);
  });
});

describe('grammar API 真实 HTTP 生命周期', () => {
  it('请求体读完后等待模型超过 100ms 仍 200，不把正常 close 当作 abort', async () => {
    await setup({ logLevel: 'fatal' });
    generator.delayMs = 250;
    const baseUrl = await app.listen({ port: 0, host: '127.0.0.1' });
    try {
      const response = await fetch(`${baseUrl}${BASE}/parse`, {
        method: 'POST',
        headers: { ...AUTH, 'content-type': 'application/json' },
        body: JSON.stringify(parsePayload()),
      });
      expect(response.status).toBe(200);
      const envelope = (await response.json()) as { code: number; data: { items: unknown[] } };
      expect(envelope.code).toBe(0);
      expect(envelope.data.items).toHaveLength(1);
      expect(generator.calls).toHaveLength(1);
      expect(grammar.putCacheCalls).toBe(1);
      expect(grammar.replaceCalls).toBe(1);
    } finally {
      await app.close();
    }
  });

  it('真实客户端断开后，等待中的生成 signal 被 abort，且不写 cache / L2', async () => {
    await setup({ logLevel: 'fatal' });
    generator.behavior = 'hang';
    const baseUrl = await app.listen({ port: 0, host: '127.0.0.1' });
    const controller = new AbortController();
    const pending = fetch(`${baseUrl}${BASE}/parse`, {
      method: 'POST',
      headers: { ...AUTH, 'content-type': 'application/json' },
      body: JSON.stringify(parsePayload()),
      signal: controller.signal,
    }).catch(() => undefined);
    try {
      await vi.waitFor(() => expect(generator.calls).toHaveLength(1));
      expect(generator.calls[0].signal.aborted).toBe(false);

      controller.abort();
      await pending;
      await vi.waitFor(() => expect(generator.calls[0].signal.aborted).toBe(true));
      await new Promise<void>((resolve) => setTimeout(resolve, 50));

      expect(grammar.putCacheCalls).toBe(0);
      expect(grammar.replaceCalls).toBe(0);
      expect(grammar.items.size).toBe(0);
    } finally {
      controller.abort();
      await pending;
      await app.close();
    }
  });
});