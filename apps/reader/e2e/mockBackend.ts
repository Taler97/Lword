import type { Page, Route } from '@playwright/test';
import {
  baseCanvas,
  clone,
  firstGrammarLayer,
  testArticle,
} from '../src/test/fixtures';
import type {
  ArticleListData,
  ArticleListItem,
  CanvasAnnotationSet,
  CanvasPayload,
  CanvasViewState,
  GrammarLayer,
} from '../src/types';

/**
 * A fake, same-origin read-service used only by the real-browser E2E suite.
 * It never calls an LLM, never uses a real token, and records every API
 * request so tests can assert both the auth header and write-method budgets.
 */
export const E2E_TOKEN = 'reader-e2e-session-only-fake-token';
export const E2E_EMAIL = 'reader@example.com';
export const E2E_PASSWORD = 'reader-e2e-not-a-secret';

export interface RecordedRequest {
  method: string;
  path: string;
  authorization: string;
  body: unknown;
}

export interface ParseRequestBody {
  text: string;
  anchor: unknown;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}

function listData(): ArticleListData {
  const item: ArticleListItem = {
    article_uid: testArticle.article_uid,
    title: testArticle.title,
    level: testArticle.level,
    word_count: testArticle.word_count,
    readability: 'moderate',
    has_canvas: true,
    author: testArticle.author,
    estimated_minutes: 4,
  };
  return { items: [item], total: 1, page: 1, page_size: 20 };
}

export class MockReadBackend {
  requests: RecordedRequest[] = [];
  canvas: CanvasPayload = clone(baseCanvas);
  grammar: GrammarLayer = clone(firstGrammarLayer);

  /** The layer returned by the next successful parse. */
  parseLayer: GrammarLayer = clone(firstGrammarLayer);
  /** Make the next N parse calls fail with a deterministic HTTP 503. */
  parseFailuresRemaining = 0;
  /** Optionally hold the next POST until the test releases this promise. */
  parseGate: Promise<void> | null = null;
  /** Make the next canvas PUT return HTTP 409 with a server version of 10. */
  conflictNextPut = false;

  async install(page: Page): Promise<void> {
    await page.route(/\/read\/|\/auth\/login$/, (route) => this.handle(route));
  }

  requestsFor(method: string, fragment: string): RecordedRequest[] {
    return this.requests.filter(
      (request) => request.method === method && request.path.includes(fragment),
    );
  }

  private async json(
    route: Route,
    status: number,
    code: number,
    message: string,
    data: unknown,
  ): Promise<void> {
    await route.fulfill({
      status,
      contentType: 'application/json',
      headers: { 'cache-control': 'no-store' },
      body: JSON.stringify({ code, message, data }),
    });
  }

  private ok(route: Route, data: unknown): Promise<void> {
    return this.json(route, 200, 0, 'ok', data);
  }

  private fail(route: Route, status: number, message: string, data: unknown = null): Promise<void> {
    return this.json(route, status, status * 100 + 100, message, data);
  }

  private async handle(route: Route): Promise<void> {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const rawBody = request.postData();
    let body: unknown = null;
    if (rawBody) {
      try {
        body = JSON.parse(rawBody) as unknown;
      } catch {
        body = rawBody;
      }
    }
    this.requests.push({
      method,
      path: url.pathname + url.search,
      authorization: (await request.headerValue('authorization')) ?? '',
      body,
    });

    if (url.pathname === '/auth/login') {
      if (method !== 'POST') {
        await this.fail(route, 405, '仅支持 POST 登录');
        return;
      }
      const email = isRecord(body) && typeof body.email === 'string' ? body.email : '';
      const password = isRecord(body) && typeof body.password === 'string' ? body.password : '';
      if (email !== E2E_EMAIL || password !== E2E_PASSWORD) {
        await this.fail(route, 401, '邮箱或密码不正确');
        return;
      }
      await this.ok(route, {
        access_token: E2E_TOKEN,
        token_type: 'Bearer',
        expires_in: 3600,
        user: { user_id: 'e2e-reader', email: E2E_EMAIL, nickname: 'E2E Reader' },
      });
      return;
    }

    if (!url.pathname.startsWith('/read/')) {
      await this.fail(route, 404, '测试后端没有此路由');
      return;
    }

    const base = `/read/articles/${encodeURIComponent(testArticle.article_uid)}`;

    if (url.pathname === '/read/articles' && method === 'GET') {
      await this.ok(route, listData());
      return;
    }
    if (url.pathname === base && method === 'GET') {
      await this.ok(route, {
        ...clone(testArticle),
        canvas_version: this.canvas.canvas_version,
        canvas_updated_at: this.canvas.updated_at,
      });
      return;
    }
    if (url.pathname === `${base}/canvas` && method === 'GET') {
      await this.ok(route, clone(this.canvas));
      return;
    }
    if (url.pathname === `${base}/grammar` && method === 'GET') {
      await this.ok(route, clone(this.grammar));
      return;
    }
    if (url.pathname === `${base}/grammar/parse` && method === 'POST') {
      if (this.parseGate) await this.parseGate;
      if (this.parseFailuresRemaining > 0) {
        this.parseFailuresRemaining -= 1;
        await this.fail(route, 503, 'AI 拆分暂不可用', null);
        return;
      }
      this.grammar = clone(this.parseLayer);
      await this.ok(route, clone(this.grammar));
      return;
    }
    if (url.pathname.startsWith(`${base}/grammar/items/`) && method === 'DELETE') {
      const itemId = decodeURIComponent(url.pathname.slice(`${base}/grammar/items/`.length));
      this.grammar = {
        ...clone(this.grammar),
        items: this.grammar.items.filter((item) => item.item_id !== itemId),
        stale_item_count: 0,
      };
      await this.ok(route, clone(this.grammar));
      return;
    }
    if (url.pathname === `${base}/canvas` && method === 'PUT') {
      if (this.conflictNextPut) {
        this.conflictNextPut = false;
        this.canvas = {
          ...clone(this.canvas),
          canvas_version: 10,
          updated_at: '2026-01-02T00:00:00.000Z',
        };
        await this.fail(route, 409, '画布已被其他页面更新', clone(this.canvas));
        return;
      }
      const putBody = isRecord(body) ? body : {};
      const annotations = putBody.annotations as CanvasAnnotationSet | undefined;
      const viewState = putBody.view_state as CanvasViewState | undefined;
      if (putBody.base_version !== this.canvas.canvas_version) {
        await this.fail(route, 409, '画布版本已过期', clone(this.canvas));
        return;
      }
      const nextVersion = this.canvas.canvas_version + 1;
      const updatedAt = `2026-01-01T00:00:${String(nextVersion % 60).padStart(2, '0')}.000Z`;
      this.canvas = {
        canvas_version: nextVersion,
        annotations: annotations ? clone(annotations) : clone(this.canvas.annotations),
        view_state: viewState ? clone(viewState) : clone(this.canvas.view_state),
        updated_at: updatedAt,
      };
      await this.ok(route, { canvas_version: nextVersion, updated_at: updatedAt });
      return;
    }

    await this.fail(route, 404, `测试后端没有此路由：${method} ${url.pathname}`);
  }
}
