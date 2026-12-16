import type { Config } from '../../src/config.js';
import { unauthorized } from '../../src/http/errors.js';
import type { TokenClaims, TokenVerifier } from '../../src/http/auth.js';
import type { CanvasRow, ArticleMeta, ReadRepository, SaveCanvasInput, SaveCanvasResult } from '../../src/query/repository.js';
import type { StateEntry, StatesView } from '../../src/domain/rate.js';
import type { SrsPort } from '../../src/clients/srs.js';
import type { NormalizeResult, WordPort, WordRef } from '../../src/clients/word.js';

export const testConfig: Config = {
  port: 3003,
  host: '127.0.0.1',
  databaseUrl: 'postgresql://test/test',
  jwksUrl: null,
  jwtIssuer: 'auth-service',
  jwtAudience: 'retain-the-word',
  wordServiceUrl: 'http://127.0.0.1:1',
  srsServiceUrl: 'http://127.0.0.1:1',
  authServiceUrl: 'http://127.0.0.1:1',
  serviceClientId: null,
  serviceClientSecret: null,
  wordTimeoutMs: 2000,
  srsTimeoutMs: 3000,
  readingWpm: 130,
  rateCacheTtlMs: 60_000,
  databasePoolMax: 5,
  dbStatementTimeoutMs: 5000,
  requestTimeoutMs: 10_000,
  rateLimitRps: 0,
  concurrencyMax: 0,
  logLevel: 'error',
};

/** 契约测试只认这两个 token：good（用户 u_00000042）/ service（service token，不该被用户接口接受）。 */
export function fakeVerifier(): TokenVerifier {
  return async (token: string): Promise<TokenClaims> => {
    if (token === 'good') {
      return { sub: 'u_00000042', token_use: 'user', scope: [], userId: 42n };
    }
    if (token === 'service') {
      return { sub: 'svc:read', token_use: 'service', scope: ['word:internal:read'], userId: null };
    }
    throw unauthorized('bad token');
  };
}

export class MemoryRepo implements ReadRepository {
  articles: ArticleMeta[] = [];
  canvases = new Map<string, CanvasRow & { userId: bigint; articleId: string }>();
  pingCalls = 0;

  async ping(): Promise<void> {
    this.pingCalls += 1;
  }

  async listArticles(levels: string[]): Promise<ArticleMeta[]> {
    return levels.length === 0 ? this.articles : this.articles.filter((article) => article.level !== null && levels.includes(article.level));
  }

  async findArticle(articleUid: string): Promise<ArticleMeta | null> {
    return this.articles.find((article) => article.article_uid === articleUid) ?? null;
  }

  async getCanvas(userId: bigint, articleId: string): Promise<CanvasRow | null> {
    const row = this.canvases.get(`${userId}:${articleId}`);
    return row ?? null;
  }

  async canvasArticleIds(userId: bigint): Promise<Set<string>> {
    return new Set([...this.canvases.values()].filter((row) => row.userId === userId).map((row) => row.articleId));
  }

  async saveCanvas(input: SaveCanvasInput): Promise<SaveCanvasResult> {
    const key = `${input.userId}:${input.articleId}`;
    const existing = this.canvases.get(key) ?? null;
    if (!existing) {
      if (input.baseVersion !== 0) {
        return { conflict: true, row: null };
      }
      const created = {
        userId: input.userId,
        articleId: input.articleId,
        canvas_version: 1,
        annotations: input.annotations,
        view_state: input.viewState,
        updated_at: new Date('2026-12-15T00:00:00.000Z'),
      };
      this.canvases.set(key, created);
      return { conflict: false, row: created };
    }
    if (existing.canvas_version !== input.baseVersion) {
      return { conflict: true, row: existing };
    }
    const updated = {
      ...existing,
      canvas_version: existing.canvas_version + 1,
      annotations: input.annotations,
      view_state: input.viewState,
      updated_at: new Date('2026-12-15T00:00:30.000Z'),
    };
    this.canvases.set(key, updated);
    return { conflict: false, row: updated };
  }
}

export class FakeSrs implements SrsPort {
  /** key = `${userId}:${wordUid}` */
  states = new Map<string, StateEntry>();
  failStates = false;
  notebookFails = new Set<string>();
  notebookCalls: string[] = [];
  notebookAuth: string[] = [];
  statesCalls: string[][] = [];

  async statesBatch(userId: bigint, wordUids: string[]): Promise<StatesView> {
    this.statesCalls.push(wordUids);
    if (this.failStates) {
      throw new Error('srs down');
    }
    const view: StatesView = new Map();
    for (const uid of wordUids) {
      const entry = this.states.get(`${userId}:${uid}`);
      if (entry) {
        view.set(uid, entry);
      }
    }
    return view;
  }

  async addNotebook(_userId: bigint, wordUid: string, userAuthorization: string): Promise<void> {
    this.notebookCalls.push(wordUid);
    this.notebookAuth.push(userAuthorization);
    if (this.notebookFails.has(wordUid)) {
      throw new Error('srs 502');
    }
  }
}

export class FakeWord implements WordPort {
  words = new Map<string, WordRef>();
  normalizeMap = new Map<string, NormalizeResult>();
  batchCalls: string[][] = [];
  failBatch = false;

  async normalize(form: string): Promise<NormalizeResult> {
    const result = this.normalizeMap.get(form);
    if (result) {
      return result;
    }
    return { form, best: null, ambiguous: false, truncated: false, matched: [] };
  }

  async batch(wordIds: string[]): Promise<{ items: WordRef[]; missing: string[] }> {
    this.batchCalls.push(wordIds);
    if (this.failBatch) {
      throw new Error('word down');
    }
    const items: WordRef[] = [];
    const missing: string[] = [];
    for (const id of wordIds) {
      const word = this.words.get(id);
      if (word) {
        items.push(word);
      } else {
        missing.push(id);
      }
    }
    return { items, missing };
  }
}

export function makeArticle(
  articleUid: string,
  body: unknown,
  overrides: Partial<ArticleMeta> = {},
): ArticleMeta {
  return {
    id: articleUid.replace('a_', ''),
    article_uid: articleUid,
    title: `title-${articleUid}`,
    body_json: body,
    word_count: 100,
    level: 'moderate',
    source: 'gutenberg',
    author: 'James Baldwin',
    source_url: 'https://example.com',
    license: 'public-domain-us',
    created_at: new Date('2026-12-01T00:00:00.000Z'),
    updated_at: new Date('2026-12-02T00:00:00.000Z'),
    ...overrides,
  };
}
