import { expect, test, type Page, type Request } from '@playwright/test';
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { clone, testArticle } from '../src/test/fixtures';
import type { Article, SentenceToken } from '../src/types';
import { E2E_EMAIL, E2E_TOKEN, MockReadBackend } from './mockBackend';

const TOKEN_KEY = 'retain_reader.access_token';
const USER_KEY = 'retain_reader.user';
const JUMP_WORD_ID = 'w_00000002';
const JUMP_WORD = {
  word_id: JUMP_WORD_ID,
  lemma: 'jump',
  phonetic_uk: '/dʒʌmp/',
  phonetic_us: '/dʒʌmp/',
  pos: 'v.',
  gloss_zh: '跳；跳跃',
};

interface LookupApiState {
  requests: { method: string; path: string; body: unknown }[];
  notebookIds: string[];
  failLookupForms: Set<string>;
  addFailuresRemaining: number;
}

function tokensFor(text: string, entries: [string, string][]): SentenceToken[] {
  let from = 0;
  return entries.map(([word, lemma]) => {
    const start = text.indexOf(word, from);
    if (start < 0) throw new Error(`Missing token ${word} in ${text}`);
    const end = start + word.length;
    from = end;
    return { text: word, start, end, lemma };
  });
}

/** The existing grammar fixture stays valid; only add the optional body-v1 tokens. */
function tokenizedArticle(): Article {
  const article = clone(testArticle) as Article;
  const [first, second] = article.body.paragraphs[0].sentences;
  const third = article.body.paragraphs[1].sentences[0];
  first.tokens = tokensFor(first.text, [
    ['Alpha', 'alpha'],
    ['one', 'one'],
    ['jumps', 'jump'],
    ['over', 'over'],
  ]);
  second.tokens = tokensFor(second.text, [
    ['Beta', 'beta'],
    ['two', 'two'],
    ['is', 'be'],
    ['here', 'here'],
  ]);
  third.tokens = tokensFor(third.text, [
    ['Gamma', 'gamma'],
    ['three', 'three'],
    ['is', 'be'],
    ['last', 'last'],
  ]);
  return article;
}

async function seedSession(page: Page): Promise<void> {
  await page.addInitScript(
    ({ tokenKey, userKey, token, user }: { tokenKey: string; userKey: string; token: string; user: string }) => {
      window.sessionStorage.setItem(tokenKey, token);
      window.sessionStorage.setItem(userKey, user);
    },
    {
      tokenKey: TOKEN_KEY,
      userKey: USER_KEY,
      token: E2E_TOKEN,
      user: JSON.stringify({ user_id: 'e2e-reader', email: E2E_EMAIL, nickname: 'E2E Reader' }),
    },
  );
}

function envelope(data: unknown, code = 0, message = 'ok') {
  return JSON.stringify({ code, message, data });
}

/** Add the two word-lookup endpoints without touching the existing reader mocks. */
async function installLookupApi(page: Page): Promise<LookupApiState> {
  const state: LookupApiState = {
    requests: [],
    notebookIds: [],
    failLookupForms: new Set(),
    addFailuresRemaining: 0,
  };
  const body = (request: Request) => {
    const raw = request.postData();
    if (!raw) return {} as Record<string, unknown>;
    try {
      const parsed: unknown = JSON.parse(raw);
      return typeof parsed === 'object' && parsed !== null ? parsed as Record<string, unknown> : {};
    } catch {
      return {} as Record<string, unknown>;
    }
  };

  await page.route(/\/read\/articles\/a1(?:\/(?:lookup|notebook))?$/, async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const parsed = body(request);
    state.requests.push({ method, path: url.pathname + url.search, body: parsed });

    if (url.pathname === '/read/articles/a1' && method === 'GET') {
      await route.fulfill({ status: 200, contentType: 'application/json', body: envelope(tokenizedArticle()) });
      return;
    }
    if (url.pathname === '/read/articles/a1/lookup' && method === 'POST') {
      const form = typeof parsed.form === 'string' ? parsed.form : '';
      if (state.failLookupForms.has(form)) {
        await route.fulfill({
          status: 502,
          contentType: 'application/json',
          body: envelope(null, 90003, '查词暂不可用'),
        });
        return;
      }
      const found = form === 'jumps';
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: envelope({
          form,
          word: found ? JUMP_WORD : null,
          matched: found
            ? [{
                word_id: JUMP_WORD_ID,
                lemma: 'jump',
                hit: 'form',
                form_type: 'third_person_singular',
                freq_band: 'high',
                freq_rank: 650,
                is_lemma: false,
              }]
            : [],
          ambiguous: false,
          found,
        }),
      });
      return;
    }
    if (url.pathname === '/read/articles/a1/notebook' && method === 'POST') {
      const ids = Array.isArray(parsed.word_ids)
        ? parsed.word_ids.filter((id): id is string => typeof id === 'string')
        : [];
      if (state.addFailuresRemaining > 0) {
        state.addFailuresRemaining -= 1;
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: envelope({
            added: [],
            failed: ids.map((word_id) => ({ word_id, code: 51201, message: '暂时无法加入生词本' })),
            total: ids.length,
            succeeded: 0,
          }),
        });
        return;
      }
      const added = ids.filter((id) => !state.notebookIds.includes(id));
      state.notebookIds.push(...added);
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: envelope({
          added,
          failed: ids.filter((id) => !added.includes(id)).map((word_id) => ({
            word_id,
            code: 51202,
            message: '已在生词本中',
          })),
          total: ids.length,
          succeeded: added.length,
        }),
      });
      return;
    }
    await route.fallback();
  });

  await page.route(/\/srs\/notebook(?:\?|$)/, async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    state.requests.push({ method: request.method(), path: url.pathname + url.search, body: null });
    if (url.pathname !== '/srs/notebook' || request.method() !== 'GET') {
      await route.fallback();
      return;
    }
    const pageNumber = Math.max(1, Number(url.searchParams.get('page')) || 1);
    const pageSize = Math.max(1, Number(url.searchParams.get('page_size')) || 20);
    const start = (pageNumber - 1) * pageSize;
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: envelope({
        items: state.notebookIds.slice(start, start + pageSize).map((word_id) => ({
          word_id,
          source: 'reader',
          added_at: '2026-12-23T00:00:00.000Z',
        })),
        page: pageNumber,
        page_size: pageSize,
        total: state.notebookIds.length,
      }),
    });
  });
  return state;
}

async function openArticle(page: Page): Promise<LookupApiState> {
  await seedSession(page);
  const readBackend = new MockReadBackend();
  await readBackend.install(page);
  const lookupApi = await installLookupApi(page);
  await page.goto(`/reader/articles/${testArticle.article_uid}`);
  await expect(page.getByRole('heading', { name: testArticle.title })).toBeVisible();
  await expect(page.getByTestId('grammar-card')).toContainText('第一项翻译');
  return lookupApi;
}

async function wordPoint(page: Page, start: number, end: number) {
  const sentence = page.locator('[data-para="0"] [data-sentence="0"] [data-l0-body]');
  await sentence.scrollIntoViewIfNeeded();
  return sentence.evaluate((host, offsets) => {
    const node = host.firstChild;
    if (!(node instanceof Text)) throw new Error('Missing sentence text node');
    const range = document.createRange();
    range.setStart(node, offsets.start);
    range.setEnd(node, Math.min(offsets.start + 1, offsets.end));
    const rect = range.getBoundingClientRect();
    return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
  }, { start, end });
}

async function tapWord(page: Page, start: number, end: number): Promise<void> {
  const point = await wordPoint(page, start, end);
  await page.mouse.click(point.x, point.y);
}

async function dialogGeometry(page: Page) {
  return page.getByRole('dialog').evaluate((element) => {
    const rect = element.getBoundingClientRect();
    return {
      top: rect.top,
      right: rect.right,
      bottom: rect.bottom,
      left: rect.left,
      width: rect.width,
      height: rect.height,
      placement: element.getAttribute('data-placement'),
      viewportWidth: window.innerWidth,
      viewportHeight: window.innerHeight,
      scrollWidth: document.documentElement.scrollWidth,
    };
  });
}

async function saveQa(page: Page, name: string, detail: Record<string, unknown> = {}): Promise<void> {
  const dir = process.env.WORD_LOOKUP_QA_DIR;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: join(dir, `${name}.png`) });
  writeFileSync(join(dir, `${name}.json`), JSON.stringify(detail, null, 2));
}

test('desktop lookup shows meaning, lets me retry a failed add, and ignores a second add', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  const api = await openArticle(page);
  await tapWord(page, 10, 15);

  const dialog = page.getByRole('dialog');
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('heading', { name: 'jumps' })).toBeVisible();
  await expect(dialog).toContainText('jump');
  await expect(dialog).toContainText('第三人称单数');
  await expect(dialog).toContainText('/dʒʌmp/');
  await expect(dialog).toContainText('跳；跳跃');
  await expect(dialog.getByRole('button', { name: '加入生词本' })).toBeEnabled();
  expect(api.requests.filter((request) => request.path.endsWith('/lookup')).map((request) => request.body)).toEqual([{ form: 'jumps' }]);

  const geometry = await dialogGeometry(page);
  expect(geometry.left).toBeGreaterThanOrEqual(0);
  expect(geometry.top).toBeGreaterThanOrEqual(0);
  expect(geometry.right).toBeLessThanOrEqual(geometry.viewportWidth);
  expect(geometry.bottom).toBeLessThanOrEqual(geometry.viewportHeight);
  expect(geometry.scrollWidth).toBeLessThanOrEqual(geometry.viewportWidth);
  expect(await page.evaluate(() => Boolean(CSS.highlights?.has('retain-lookup')))).toBe(true);
  await saveQa(page, 'word-lookup-desktop', { geometry, api: api.requests });

  api.addFailuresRemaining = 1;
  await dialog.getByRole('button', { name: '加入生词本' }).click();
  await expect(dialog.getByRole('alert')).toContainText('加入生词本失败，请稍后再试');
  await expect(dialog.getByRole('button', { name: '加入生词本' })).toBeEnabled();
  // A partial add failure is shown beside the retry button, not as a toast.
  await expect.poll(() => api.notebookIds.length).toBe(0);

  await dialog.getByRole('button', { name: '加入生词本' }).click();
  await expect(dialog.getByRole('button', { name: '已加入生词本' })).toBeDisabled();
  await expect(page.locator('.word-lookup-toast')).toContainText('已加入生词本');
  await expect.poll(() => api.notebookIds).toEqual([JUMP_WORD_ID]);
  await expect(dialog.getByRole('alert')).toHaveCount(0);

  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
  await expect.poll(() => page.evaluate(() => Boolean(CSS.highlights?.has('retain-lookup')))).toBe(false);

  await page.waitForTimeout(800);
  await tapWord(page, 10, 15);
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('button', { name: '已加入生词本' })).toBeDisabled();
  expect(api.requests.filter((request) => request.method === 'POST' && request.path.endsWith('/notebook'))).toHaveLength(2);
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
});

test('an unknown word has an empty state and no notebook CTA', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  const api = await openArticle(page);
  await tapWord(page, 16, 20);
  const dialog = page.getByRole('dialog');
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('未收录');
  await expect(dialog).toContainText('词典中暂时没有这个词条。');
  await expect(dialog.getByRole('button', { name: '加入生词本' })).toHaveCount(0);
  expect(api.requests.filter((request) => request.path.includes('/srs/notebook'))).toHaveLength(0);
  expect(api.requests.filter((request) => request.method === 'POST' && request.path.endsWith('/lookup')).map((request) => request.body)).toEqual([{ form: 'over' }]);
});

test('a busy dictionary closes the lookup window and shows a toast', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  const api = await openArticle(page);
  api.failLookupForms.add('jumps');
  await tapWord(page, 10, 15);
  await expect(page.getByText('查词暂时不可用，稍后再试')).toBeVisible();
  await expect(page.getByRole('dialog')).toHaveCount(0);

  api.failLookupForms.delete('jumps');
  await page.waitForTimeout(800);
  await tapWord(page, 10, 15);
  await expect(page.getByRole('dialog')).toBeVisible();
  await expect(page.getByRole('dialog').getByRole('heading', { name: 'jumps' })).toBeVisible();
});

test.describe('phone lookup', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });

  test('holding a word opens one lookup without selecting a sentence', async ({ page }) => {
    const api = await openArticle(page);
    const point = await wordPoint(page, 10, 15);
    const client = await page.context().newCDPSession(page);
    await client.send('Input.dispatchTouchEvent', {
      type: 'touchStart',
      touchPoints: [{ x: point.x, y: point.y, id: 1, radiusX: 2, radiusY: 2, force: 1 }],
    });
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    expect(await page.evaluate(() => window.getSelection()?.toString() ?? '')).toBe('');
    await client.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
    await expect(dialog.getByRole('heading', { name: 'jumps' })).toBeVisible();
    await expect(dialog.getByRole('button', { name: '加入生词本' })).toBeEnabled();
    expect(api.requests.filter((request) => request.method === 'POST' && request.path.endsWith('/lookup'))).toHaveLength(1);

    const geometry = await dialogGeometry(page);
    expect(geometry.left).toBeGreaterThanOrEqual(0);
    expect(geometry.top).toBeGreaterThanOrEqual(0);
    expect(geometry.right).toBeLessThanOrEqual(geometry.viewportWidth);
    expect(geometry.bottom).toBeLessThanOrEqual(geometry.viewportHeight - 70);
    expect(geometry.width).toBeLessThanOrEqual(geometry.viewportWidth - 24);
    expect(geometry.scrollWidth).toBeLessThanOrEqual(geometry.viewportWidth);
    await saveQa(page, 'word-lookup-mobile', { geometry, api: api.requests });
  });
});
