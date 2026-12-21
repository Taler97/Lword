import { readFileSync } from 'node:fs';
import { createServer, type IncomingHttpHeaders, type Server } from 'node:http';
import type { FastifyInstance } from 'fastify';
import { Client, Pool } from 'pg';
import { afterAll, beforeAll, beforeEach, describe, expect, it } from 'vitest';
import { buildApp } from '../../src/app.js';
import { HttpGrammarGenerator } from '../../src/clients/grammar.js';
import type { Config } from '../../src/config.js';
import { anchorHash, sha256Hex, type GrammarAnchor, type GrammarResult } from '../../src/domain/grammar.js';
import {
  GRAMMAR_PARSER,
  buildGrammarCorrectionMessages,
  buildGrammarMessages,
} from '../../src/domain/grammar-version.js';
import { createDb } from '../../src/query/db.js';
import { KyselyGrammarRepository } from '../../src/query/grammar-repository.js';
import { KyselyReadRepository } from '../../src/query/kysely-repository.js';
import { FakeSrs, FakeWord, fakeVerifier, testConfig } from '../contract/fakes.js';

/**
 * 阅读语法 LLM 调用链路真库用例：真实 Fastify / GrammarService / HttpGrammarGenerator
 * → 本地 mock Chat Completions（不访问外网）→ 真 Postgres 缓存与 L2。
 *
 * 默认跳过；需要 READ_TEST_DATABASE_URL 指向有建库权限的连接：
 *
 *   READ_TEST_DATABASE_URL=postgresql://… npm test -- grammar-llm-mock
 *
 * 每次只建一次性的 read_grammar_it_test 库并回放 baseline，结束后 DROP，不碰真实数据。
 */
const databaseUrl = process.env.READ_TEST_DATABASE_URL;
const TEST_DB = 'read_grammar_it_test';
const MOCK_API_KEY = 'test-grammar-key';
const AUTH = { authorization: 'Bearer good' };
const BASE = '/read/articles/a_000001/grammar';

const BASELINE = readFileSync(
  new URL('../../../../db/baseline/05-svc_read.sql', import.meta.url),
  'utf8',
);

function baselineSql(): string {
  // baseline 是 pg_dump 产物，带 ALTER ... OWNER TO svc_read；临时库里用不到。
  return BASELINE.split('\n')
    .filter((line) => !/OWNER TO svc_read/.test(line))
    .join('\n');
}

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

const WHOLE_TEXT = 'The dog runs fast. It is happy. Really.';
const WHOLE_ANCHOR: GrammarAnchor = { start: pos(0, 0, 0), end: pos(0, 2, 8) };
const MOCK_OUTPUT: GrammarResult = {
  translation_zh: '  狗跑得快。 ',
  structure: {
    trunk: [
      { start: 32, end: 38 },
      { start: 0, end: 17 },
      { start: 19, end: 30 },
    ],
    predicates: [
      { start: 22, end: 24 },
      { start: 8, end: 12 },
    ],
    modifiers: [],
  },
};
const NORMALIZED_OUTPUT: GrammarResult = {
  translation_zh: '狗跑得快。',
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

type CapturedRequest = {
  method: string;
  url: string;
  headers: IncomingHttpHeaders;
  body: Record<string, unknown>;
};

type MockReply = { status?: number; body: unknown; delayMs?: number };

/** 只实现 OpenAI Chat Completions 的最小响应形状，由每个用例决定回什么。 */
class MockChatCompletions {
  requests: CapturedRequest[] = [];
  responder: (request: CapturedRequest, index: number) => MockReply = () => {
    throw new Error('mock responder is not configured');
  };
  baseUrl = '';
  private server: Server | null = null;

  async start(): Promise<void> {
    const server = createServer((request, response) => {
      let raw = '';
      request.setEncoding('utf8');
      request.on('data', (chunk: string) => {
        raw += chunk;
      });
      request.on('end', () => {
        const captured: CapturedRequest = {
          method: request.method ?? '',
          url: request.url ?? '',
          headers: request.headers,
          body: JSON.parse(raw) as Record<string, unknown>,
        };
        this.requests.push(captured);
        const reply = this.responder(captured, this.requests.length - 1);
        const send = (): void => {
          if (response.writableEnded || response.destroyed) return;
          response.writeHead(reply.status ?? 200, { 'content-type': 'application/json' });
          response.end(JSON.stringify(reply.body));
        };
        if (reply.delayMs) {
          setTimeout(send, reply.delayMs).unref();
        } else {
          send();
        }
      });
    });
    this.server = server;
    await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
    const address = server.address();
    if (!address || typeof address === 'string') {
      throw new Error('mock LLM server has no TCP port');
    }
    this.baseUrl = `http://127.0.0.1:${address.port}`;
  }

  async close(): Promise<void> {
    if (!this.server) return;
    this.server.closeAllConnections();
    await new Promise<void>((resolve) => this.server!.close(() => resolve()));
    this.server = null;
  }
}

function chatCompletion(content: string): unknown {
  return { choices: [{ index: 0, message: { role: 'assistant', content } }] };
}

describe.skipIf(!databaseUrl)('grammar LLM chain（真库 + mock Chat Completions）', () => {
  let admin: Pool | undefined;
  let pool: Pool;
  let app: FastifyInstance;
  let llm: MockChatCompletions;
  let articleId: string;

  function makeApp(overrides: Partial<Config> = {}): FastifyInstance {
    const config: Config = {
      ...testConfig,
      logLevel: 'fatal',
      // 末尾多余斜杠也一并验证会被 client 去掉。
      grammarLlmBaseUrl: `${llm.baseUrl}//`,
      grammarLlmApiKey: MOCK_API_KEY,
      // 给并行跑整套测试时的 SQL 竞争留足余量；超时用例自己建更短的 app。
      grammarLlmTimeoutMs: 5_000,
      ...overrides,
    };
    return buildApp({
      config,
      repo: new KyselyReadRepository(createDb(pool)),
      srs: new FakeSrs(),
      word: new FakeWord(),
      grammarRepo: new KyselyGrammarRepository(createDb(pool)),
      grammarGenerator: new HttpGrammarGenerator(config),
      verifier: fakeVerifier(),
    });
  }

  beforeAll(async () => {
    admin = new Pool({ connectionString: databaseUrl, max: 1 });
    await admin.query(`DROP DATABASE IF EXISTS ${TEST_DB} WITH (FORCE)`);
    await admin.query(`CREATE DATABASE ${TEST_DB}`);

    const url = new URL(databaseUrl as string);
    url.pathname = `/${TEST_DB}`;
    const testUrl = url.toString();

    const setup = new Client({ connectionString: testUrl });
    await setup.connect();
    await setup.query(baselineSql());
    await setup.end();

    pool = new Pool({ connectionString: testUrl, max: 4 });
    const seeded = await pool.query(
      `INSERT INTO articles
         (article_uid, title, body_json, word_count, level, source, author, license)
       VALUES ($1, $2, $3::jsonb, 100, 'moderate', 'builtin', NULL, NULL)
       RETURNING id`,
      ['a_000001', 'The Dog and Its Shadow', JSON.stringify(articleBody())],
    );
    articleId = String(seeded.rows[0].id);

    llm = new MockChatCompletions();
    await llm.start();

    app = makeApp();
    await app.ready();
  });

  afterAll(async () => {
    await app?.close();
    await llm?.close();
    await pool?.end();
    if (admin) {
      await admin.query(`DROP DATABASE IF EXISTS ${TEST_DB} WITH (FORCE)`);
      await admin.end();
    }
  });

  beforeEach(async () => {
    await pool.query('TRUNCATE grammar_parse_cache, user_article_grammar_items');
    llm.requests.length = 0;
    llm.responder = () => ({ body: chatCompletion(JSON.stringify(MOCK_OUTPUT)) });
  });

  function postParse() {
    return app.inject({
      method: 'POST',
      url: `${BASE}/parse`,
      headers: AUTH,
      payload: { text: WHOLE_TEXT, anchor: WHOLE_ANCHOR },
    });
  }

  async function grammarCounts(): Promise<{ cache: number; items: number }> {
    const result = await pool.query<{ cache: number; items: number }>(
      `SELECT
         (SELECT count(*)::int FROM grammar_parse_cache) AS cache,
         (SELECT count(*)::int FROM user_article_grammar_items) AS items`,
    );
    return result.rows[0];
  }

  it('POST → mock Chat Completions → 严格校验 → 缓存/L2 → GET → 缓存命中 → DELETE', async () => {
    const first = await postParse();
    expect(first.statusCode).toBe(200);
    expect(first.json()).toMatchObject({ code: 0, message: 'ok' });
    const layer = first.json().data;
    expect(layer).toMatchObject({
      version: 1,
      parser_version: GRAMMAR_PARSER.parserVersion,
      stale_item_count: 0,
    });
    expect(layer.items).toHaveLength(1);
    const item = layer.items[0];
    expect(item).toEqual({
      item_id: expect.stringMatching(/^g_[0-9a-f]{32}$/),
      anchor: WHOLE_ANCHOR,
      text_hash: sha256Hex(WHOLE_TEXT),
      parser_version: GRAMMAR_PARSER.parserVersion,
      translation_zh: NORMALIZED_OUTPUT.translation_zh,
      structure: NORMALIZED_OUTPUT.structure,
    });

    // 实际发出的 OpenAI-compatible 请求：地址、鉴权、模型、固定参数、prompt 与选区文本。
    expect(llm.requests).toHaveLength(1);
    const request = llm.requests[0];
    expect(request.method).toBe('POST');
    expect(request.url).toBe('/chat/completions');
    expect(request.headers.authorization).toBe(`Bearer ${MOCK_API_KEY}`);
    expect(String(request.headers['content-type'])).toContain('application/json');
    expect(request.body).toEqual({
      model: GRAMMAR_PARSER.modelId,
      messages: buildGrammarMessages(WHOLE_TEXT),
      enable_thinking: false,
      temperature: 0,
      response_format: { type: 'json_object' },
    });

    // mock 的乱序 trunk/predicates + 带首尾空白的翻译已规范化，并真正落进真实 Postgres 的两张表。
    const cacheRows = await pool.query(
      'SELECT text_hash, parser_version, result_json FROM grammar_parse_cache',
    );
    expect(cacheRows.rows).toEqual([
      {
        text_hash: sha256Hex(WHOLE_TEXT),
        parser_version: GRAMMAR_PARSER.parserVersion,
        result_json: NORMALIZED_OUTPUT,
      },
    ]);
    const itemRows = await pool.query(
      `SELECT item_id, user_id::text AS user_id, article_id::text AS article_id,
              anchor, anchor_hash, text_hash, parser_version, result_json
         FROM user_article_grammar_items ORDER BY id`,
    );
    expect(itemRows.rows).toEqual([
      {
        item_id: item.item_id,
        user_id: '42',
        article_id: articleId,
        anchor: WHOLE_ANCHOR,
        anchor_hash: anchorHash(WHOLE_ANCHOR),
        text_hash: sha256Hex(WHOLE_TEXT),
        parser_version: GRAMMAR_PARSER.parserVersion,
        result_json: NORMALIZED_OUTPUT,
      },
    ]);

    const got = await app.inject({ method: 'GET', url: BASE, headers: AUTH });
    expect(got.statusCode).toBe(200);
    expect(got.json().data).toEqual(layer);
    expect(llm.requests).toHaveLength(1);

    const cached = await postParse();
    expect(cached.statusCode).toBe(200);
    const cachedLayer = cached.json().data;
    expect(cachedLayer.items).toHaveLength(1);
    expect(cachedLayer.items[0].item_id).not.toBe(item.item_id);
    expect(cachedLayer.items[0].translation_zh).toBe(NORMALIZED_OUTPUT.translation_zh);
    expect(cachedLayer.items[0].structure).toEqual(NORMALIZED_OUTPUT.structure);
    expect(llm.requests).toHaveLength(1);
    const itemsAfterHit = await pool.query('SELECT item_id FROM user_article_grammar_items');
    expect(itemsAfterHit.rows).toEqual([{ item_id: cachedLayer.items[0].item_id }]);
    expect((await grammarCounts()).cache).toBe(1);

    const deleted = await app.inject({
      method: 'DELETE',
      url: `${BASE}/items/${cachedLayer.items[0].item_id}`,
      headers: AUTH,
    });
    expect(deleted.statusCode).toBe(200);
    expect(deleted.json().data).toMatchObject({
      version: 1,
      parser_version: GRAMMAR_PARSER.parserVersion,
      items: [],
      stale_item_count: 0,
    });
    expect((await grammarCounts()).items).toBe(0);
    const afterDelete = await app.inject({ method: 'GET', url: BASE, headers: AUTH });
    expect(afterDelete.json().data.items).toEqual([]);

    // DELETE 只删 L2，不清共享缓存：再 parse 仍不再调模型。
    const reparsed = await postParse();
    expect(reparsed.statusCode).toBe(200);
    expect(reparsed.json().data.items).toHaveLength(1);
    expect(reparsed.json().data.items[0].item_id).not.toBe(cachedLayer.items[0].item_id);
    expect(llm.requests).toHaveLength(1);
  });

  it('mock 两次都返回非 JSON / 不合法结构 → 502 / 90004，每次调两次模型且不落缓存或 L2', async () => {
    const contents = [
      '这不是 JSON',
      JSON.stringify({ translation_zh: '狗跑得快。', structure: { ...MOCK_OUTPUT.structure, trunk: [] } }),
      JSON.stringify({ ...MOCK_OUTPUT, translation_zh: '' }),
      JSON.stringify({ ...MOCK_OUTPUT, extra: true }),
    ];
    for (const content of contents) {
      llm.responder = () => ({ body: chatCompletion(content) });
      const before = llm.requests.length;
      const response = await postParse();
      expect(response.statusCode).toBe(502);
      expect(response.json()).toMatchObject({ code: 90004, data: null });
      expect(response.body).not.toContain('这不是 JSON');
      expect(llm.requests).toHaveLength(before + 2);
      expect(await grammarCounts()).toEqual({ cache: 0, items: 0 });
    }
  });

  it('mock 首次不合法、第二次合法 → 恰好两次调用，纠错请求带首答与校验错误，只写最终结果', async () => {
    const invalid = JSON.stringify({
      translation_zh: '狗跑得快。',
      structure: { ...MOCK_OUTPUT.structure, trunk: [] },
    });
    llm.responder = (_request, index) => ({
      body: chatCompletion(index === 0 ? invalid : JSON.stringify(MOCK_OUTPUT)),
    });

    const response = await postParse();
    expect(response.statusCode).toBe(200);
    expect(llm.requests).toHaveLength(2);
    expect(llm.requests[0].body.messages).toEqual(buildGrammarMessages(WHOLE_TEXT));
    expect(llm.requests[1].body.messages).toEqual(
      buildGrammarCorrectionMessages(
        WHOLE_TEXT,
        invalid,
        'structure.trunk must contain at least one span',
      ),
    );
    expect(llm.requests[1].body).toMatchObject({ enable_thinking: false });
    expect(await grammarCounts()).toEqual({ cache: 1, items: 1 });

    const cacheRows = await pool.query(
      'SELECT parser_version, result_json FROM grammar_parse_cache',
    );
    expect(cacheRows.rows).toEqual([
      { parser_version: GRAMMAR_PARSER.parserVersion, result_json: NORMALIZED_OUTPUT },
    ]);

    const cached = await postParse();
    expect(cached.statusCode).toBe(200);
    expect(llm.requests).toHaveLength(2);
    expect(cached.json().data.items[0].parser_version).toBe(GRAMMAR_PARSER.parserVersion);
  });

  it('mock 返回 HTTP 500 → 502 / 90004，不泄漏上游响应，不写库', async () => {
    llm.responder = () => ({ status: 500, body: { error: 'upstream secret body' } });
    const response = await postParse();
    expect(response.statusCode).toBe(502);
    expect(response.json()).toMatchObject({ code: 90004, data: null });
    expect(response.body).not.toContain('upstream secret body');
    expect(llm.requests).toHaveLength(1);
    expect(await grammarCounts()).toEqual({ cache: 0, items: 0 });
  });

  it('mock 延迟超过超时 → 502 / 90004，不等完整延迟，不写库', async () => {
    const timeoutApp = makeApp({ grammarLlmTimeoutMs: 400 });
    try {
      await timeoutApp.ready();
      llm.responder = () => ({
        body: chatCompletion(JSON.stringify(MOCK_OUTPUT)),
        delayMs: 3000,
      });
      const startedAt = Date.now();
      const response = await timeoutApp.inject({
        method: 'POST',
        url: `${BASE}/parse`,
        headers: AUTH,
        payload: { text: WHOLE_TEXT, anchor: WHOLE_ANCHOR },
      });
      const elapsed = Date.now() - startedAt;
      expect(response.statusCode).toBe(502);
      expect(response.json()).toMatchObject({ code: 90004, data: null });
      expect(elapsed).toBeLessThan(2000);
      expect(llm.requests).toHaveLength(1);
      expect(await grammarCounts()).toEqual({ cache: 0, items: 0 });
    } finally {
      await timeoutApp.close();
    }
  });

  it('未配置 GRAMMAR_LLM_API_KEY → 502 / 90004，不发起 mock 请求也不写库', async () => {
    const noKeyApp = makeApp({ grammarLlmApiKey: null });
    try {
      await noKeyApp.ready();
      const response = await noKeyApp.inject({
        method: 'POST',
        url: `${BASE}/parse`,
        headers: AUTH,
        payload: { text: WHOLE_TEXT, anchor: WHOLE_ANCHOR },
      });
      expect(response.statusCode).toBe(502);
      expect(response.json()).toMatchObject({ code: 90004, data: null });
      expect(llm.requests).toHaveLength(0);
      expect(await grammarCounts()).toEqual({ cache: 0, items: 0 });
    } finally {
      await noKeyApp.close();
    }
  });
});