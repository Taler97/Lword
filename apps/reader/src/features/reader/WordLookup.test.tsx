import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { useRef } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SessionProvider } from '../../session';
import type { Article, ArticleBody } from '../../types';
import { deferred, ok, readRequest, type RecordedRequest } from '../../test/http';
import type { LookupResult, NotebookAddResult, NotebookPage } from '../../domain/wordLookup';
import { ArticleBodyView } from './ArticleBodyView';
import { WordLookup } from './WordLookup';

if (!Range.prototype.getClientRects) {
  Range.prototype.getClientRects = (() => [] as unknown as DOMRectList) as typeof Range.prototype.getClientRects;
}
if (!Range.prototype.getBoundingClientRect) {
  Range.prototype.getBoundingClientRect = (() => new DOMRect(0, 0, 0, 0)) as typeof Range.prototype.getBoundingClientRect;
}

const WORD_RECTS: Record<string, DOMRect> = {
  She: new DOMRect(20, 100, 30, 24),
  recommended: new DOMRect(60, 100, 100, 24),
  it: new DOMRect(170, 100, 22, 24),
};

const body: ArticleBody = {
  version: 1,
  paragraphs: [
    {
      sentences: [
        {
          text: 'She recommended it.',
          tokens: [
            { text: 'She', start: 0, end: 3, lemma: 'she', word_uid: 'w_00000003' },
            { text: 'recommended', start: 4, end: 15, lemma: 'recommend', word_uid: 'w_00000001' },
            { text: 'it', start: 16, end: 18, lemma: 'it', word_uid: 'w_00000002' },
          ],
        },
      ],
    },
  ],
};

const article: Article = {
  article_uid: 'a_lookup',
  title: 'Lookup test',
  level: 'B1',
  word_count: 3,
  body,
};

const foundLookup: LookupResult = {
  form: 'recommended',
  word: {
    word_id: 'w_00000001',
    lemma: 'recommend',
    phonetic_uk: '/ˌrekəˈmend/',
    phonetic_us: '/ˌrekəˈmend/',
    pos: 'v.',
    gloss_zh: '推荐；建议',
  },
  matched: [
    {
      word_id: 'w_00000001',
      lemma: 'recommend',
      hit: 'form',
      form_type: 'past',
      freq_band: 'A1',
      freq_rank: 100,
      is_lemma: false,
    },
    {
      word_id: 'w_00000001',
      lemma: 'recommend',
      hit: 'form',
      form_type: 'past_participle',
      freq_band: 'A1',
      freq_rank: 100,
      is_lemma: false,
    },
    {
      word_id: 'w_00000004',
      lemma: 'recommendation',
      hit: 'form',
      form_type: 'plural',
      freq_band: 'B1',
      freq_rank: 3000,
      is_lemma: false,
    },
  ],
  ambiguous: true,
  found: true,
};

function renderLookup(onClearSelection = vi.fn()) {
  function Harness() {
    const rootRef = useRef<HTMLDivElement>(null);
    return (
      <>
        <ArticleBodyView body={article.body} rootRef={rootRef} />
        <WordLookup article={article} rootRef={rootRef} onClearSelection={onClearSelection} />
      </>
    );
  }
  return { onClearSelection, ...render(<SessionProvider><Harness /></SessionProvider>) };
}

function pointerEvent(
  type: string,
  point: { x: number; y: number },
  extras: { pointerType?: string; pointerId?: number } = {},
) {
  const event = new Event(type, { bubbles: true, cancelable: true });
  const properties: Record<string, unknown> = {
    pointerId: extras.pointerId ?? 1,
    pointerType: extras.pointerType ?? 'mouse',
    isPrimary: true,
    button: 0,
    clientX: point.x,
    clientY: point.y,
  };
  for (const [key, value] of Object.entries(properties)) {
    Object.defineProperty(event, key, { configurable: true, value });
  }
  return event;
}

function bodyHost(container: HTMLElement, text: string): HTMLElement {
  const host = Array.from(container.querySelectorAll<HTMLElement>('[data-l0-body]')).find(
    (element) => element.textContent?.includes(text),
  );
  if (!host) throw new Error('Missing sentence host for ' + text);
  return host;
}

function pointFor(text: string) {
  const rect = WORD_RECTS[text];
  if (!rect) throw new Error('Missing rect for ' + text);
  return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
}

function firePointer(target: Element, type: string, point: { x: number; y: number }, extras = {}) {
  fireEvent(target, pointerEvent(type, point, extras));
}

function tapWord(container: HTMLElement, text: string, pointerType = 'mouse') {
  const host = bodyHost(container, text);
  const point = pointFor(text);
  firePointer(host, 'pointerdown', point, { pointerType });
  firePointer(host, 'pointerup', point, { pointerType });
  return host;
}

function installFetch(handler: (request: RecordedRequest, requests: RecordedRequest[]) => Response | Promise<Response>) {
  const requests: RecordedRequest[] = [];
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = readRequest(input, init, requests.length);
    requests.push(request);
    return handler(request, requests);
  });
  vi.stubGlobal('fetch', fetchMock);
  return { requests, fetchMock };
}

function emptyNotebook(): NotebookPage {
  return { items: [], page: 1, page_size: 100, total: 0 };
}

beforeEach(() => {
  window.sessionStorage.setItem('retain_reader.access_token', 'lookup-test-token');
  Object.defineProperty(window, 'innerWidth', { configurable: true, value: 1024 });
  Object.defineProperty(window, 'innerHeight', { configurable: true, value: 768 });
  Object.defineProperty(window, 'matchMedia', {
    configurable: true,
    value: vi.fn((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(() => false),
    })),
  });
  vi.spyOn(Range.prototype, 'getClientRects').mockImplementation(function (this: Range) {
    const rect = WORD_RECTS[this.toString()];
    return (rect ? [rect] : []) as unknown as DOMRectList;
  });
  vi.spyOn(Range.prototype, 'getBoundingClientRect').mockImplementation(function (this: Range) {
    return WORD_RECTS[this.toString()] ?? new DOMRect(0, 0, 0, 0);
  });
  const originalElementRect = HTMLElement.prototype.getBoundingClientRect;
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    if (this.classList.contains('word-pop')) return new DOMRect(0, 0, 352, 240);
    return originalElementRect.call(this);
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  window.sessionStorage.clear();
});

describe('WordLookup', () => {
  it('opens only after a tap, posts the whole token, and arrives anchored below it', async () => {
    const lookupResponse = deferred<Response>();
    const { requests } = installFetch((request) => {
      if (request.method === 'POST' && request.pathname === '/read/articles/a_lookup/lookup') {
        return lookupResponse.promise;
      }
      if (request.pathname === '/srs/notebook') return ok(emptyNotebook());
      throw new Error('Unexpected request: ' + request.method + ' ' + request.pathname);
    });
    const { container, onClearSelection } = renderLookup();
    const host = bodyHost(container, 'recommended');
    const point = pointFor('recommended');
    firePointer(host, 'pointerdown', point);
    expect(requests).toHaveLength(0);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    firePointer(host, 'pointerup', point);
    expect(onClearSelection).toHaveBeenCalledTimes(1);
    expect(requests).toHaveLength(1);
    expect(requests[0]).toMatchObject({
      pathname: '/read/articles/a_lookup/lookup',
      method: 'POST',
      body: { form: 'recommended' },
    });
    const dialog = await screen.findByRole('dialog', { name: 'recommended' });
    expect(within(dialog).getByRole('status')).toHaveTextContent('正在查词…');
    expect(dialog.dataset.placement).toBe('below');
    expect(parseFloat(dialog.style.maxHeight)).toBe(616);
    expect(dialog.style.top).toBe('136px');
    expect(dialog.style.left).toBe('12px');
    await act(async () => {
      lookupResponse.resolve(ok(foundLookup));
      await lookupResponse.promise;
    });
    await screen.findByText('推荐；建议');
    expect(dialog).toHaveTextContent('原文 recommended → recommend · 过去式 / 过去分词');
    expect(within(dialog).getAllByText('/ˌrekəˈmend/')).toHaveLength(2);
    expect(within(dialog).getByText('UK')).toBeInTheDocument();
    expect(within(dialog).getByText('US')).toBeInTheDocument();
    expect(within(dialog).getByText('v.')).toBeInTheDocument();
    expect(within(dialog).getByText('这个词有 3 个匹配')).toBeInTheDocument();
    // Two matches belong to the selected word_id; each is marked as the current dictionary entry.
    expect(within(dialog).getAllByText('当前词条')).toHaveLength(2);
    expect(within(dialog).getByText('recommendation')).toBeInTheDocument();
    expect(within(dialog).getByText('释义来源：词典返回')).toBeInTheDocument();
    expect(await within(dialog).findByRole('button', { name: '加入生词本' })).toBeEnabled();
    expect(requests.map((request) => request.pathname)).toEqual([
      '/read/articles/a_lookup/lookup',
      '/srs/notebook',
    ]);
  });

  it('checks every notebook page using the server membership and disables a member CTA', async () => {
    const pages: NotebookPage[] = [
      { items: [{ word_id: 'w_00000009', source: 'reading', added_at: '2026-01-01T00:00:00Z' }], page: 1, page_size: 100, total: 150 },
      { items: [{ word_id: 'w_00000001', source: 'reading', added_at: '2026-01-01T00:00:00Z' }], page: 2, page_size: 100, total: 150 },
    ];
    const { requests } = installFetch((request) => {
      if (request.pathname === '/read/articles/a_lookup/lookup') return ok(foundLookup);
      if (request.pathname === '/srs/notebook') {
        const page = Number(new URL(request.url).searchParams.get('page'));
        return ok(pages[page - 1]);
      }
      throw new Error('Unexpected request: ' + request.pathname);
    });
    const { container } = renderLookup();
    tapWord(container, 'recommended');
    const dialog = await screen.findByRole('dialog', { name: 'recommended' });
    const memberButton = await within(dialog).findByRole('button', { name: '已加入生词本' });
    expect(memberButton).toBeDisabled();
    expect(requests.filter((request) => request.pathname === '/srs/notebook')).toHaveLength(2);
    expect(requests[1].search).toBe('?page=1&page_size=100');
    expect(requests[2].search).toBe('?page=2&page_size=100');
    expect(requests.some((request) => request.method === 'POST' && request.pathname !== '/read/articles/a_lookup/lookup')).toBe(false);
  });

  it('ignores a late response for the previous word after another word is tapped', async () => {
    const pendingLookups: Array<ReturnType<typeof deferred<Response>>> = [];
    const { requests } = installFetch((request) => {
      if (request.pathname === '/read/articles/a_lookup/lookup') {
        const pending = deferred<Response>();
        pendingLookups.push(pending);
        return pending.promise;
      }
      if (request.pathname === '/srs/notebook') return ok(emptyNotebook());
      throw new Error('Unexpected request: ' + request.pathname);
    });
    const { container } = renderLookup();
    tapWord(container, 'She');
    await screen.findByRole('dialog', { name: 'She' });
    tapWord(container, 'recommended');
    const dialog = await screen.findByRole('dialog', { name: 'recommended' });
    expect(requests.filter((request) => request.pathname.endsWith('/lookup'))).toHaveLength(2);
    expect(requests[1].body).toEqual({ form: 'recommended' });
    expect(requests[0].signal?.aborted).toBe(true);
    const late: LookupResult = {
      ...foundLookup,
      form: 'she',
      word: { ...foundLookup.word!, word_id: 'w_00000003', lemma: 'she', gloss_zh: '她' },
      matched: [],
      ambiguous: false,
    };
    await act(async () => {
      pendingLookups[0].resolve(ok(late));
      await pendingLookups[0].promise;
    });
    expect(screen.getByRole('dialog', { name: 'recommended' })).toHaveTextContent('正在查词…');
    expect(screen.queryByText('她')).not.toBeInTheDocument();
    await act(async () => {
      pendingLookups[1].resolve(ok(foundLookup));
      await pendingLookups[1].promise;
    });
    expect(await within(dialog).findByText('推荐；建议')).toBeInTheDocument();
  });

  it('shows an uncollected word without a notebook CTA or membership request', async () => {
    const notFound: LookupResult = { form: 'recommended', word: null, matched: [], ambiguous: false, found: false };
    const { requests } = installFetch((request) => {
      if (request.pathname === '/read/articles/a_lookup/lookup') return ok(notFound);
      throw new Error('Unexpected request: ' + request.pathname);
    });
    const { container } = renderLookup();
    tapWord(container, 'recommended');
    const dialog = await screen.findByRole('dialog', { name: 'recommended' });
    expect(await within(dialog).findByText('未收录')).toBeInTheDocument();
    expect(within(dialog).getByText('词典中暂时没有这个词条。')).toBeInTheDocument();
    expect(within(dialog).queryByRole('button', { name: /加入生词本/ })).not.toBeInTheDocument();
    expect(requests).toHaveLength(1);
  });

  it('closes on a lookup failure and keeps the page available with one toast', async () => {
    installFetch((request) => {
      if (request.pathname === '/read/articles/a_lookup/lookup') {
        return Promise.reject(new TypeError('offline'));
      }
      throw new Error('Unexpected request: ' + request.pathname);
    });
    const { container } = renderLookup();
    tapWord(container, 'recommended');
    expect(await screen.findByText('查词暂时不可用，稍后再试')).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(container.querySelectorAll('[data-l0-body]')).toHaveLength(1);
  });

  it('adds the matched word_id, shows success, and sends only one add request', async () => {
    const { requests } = installFetch((request) => {
      if (request.pathname === '/read/articles/a_lookup/lookup') return ok(foundLookup);
      if (request.method === 'GET' && request.pathname === '/srs/notebook') return ok(emptyNotebook());
      if (request.method === 'POST' && request.pathname === '/read/articles/a_lookup/notebook') {
        const result: NotebookAddResult = { added: ['w_00000001'], failed: [], total: 1, succeeded: 1 };
        return ok(result);
      }
      throw new Error('Unexpected request: ' + request.method + ' ' + request.pathname);
    });
    const { container } = renderLookup();
    tapWord(container, 'recommended');
    const dialog = await screen.findByRole('dialog', { name: 'recommended' });
    const addButton = await within(dialog).findByRole('button', { name: '加入生词本' });
    expect(addButton).toBeEnabled();
    fireEvent.click(addButton);
    const addedButton = await within(dialog).findByRole('button', { name: '已加入生词本' });
    expect(addedButton).toBeDisabled();
    expect(screen.getAllByText('已加入生词本').length).toBeGreaterThanOrEqual(1);
    const addRequests = requests.filter((request) => request.pathname === '/read/articles/a_lookup/notebook');
    expect(addRequests).toHaveLength(1);
    expect(addRequests[0].body).toEqual({ word_ids: ['w_00000001'] });
    fireEvent.click(addedButton);
    expect(requests.filter((request) => request.pathname === '/read/articles/a_lookup/notebook')).toHaveLength(1);
  });

  it('keeps add available after a partial failure and succeeds on retry', async () => {
    let addAttempts = 0;
    installFetch((request) => {
      if (request.pathname === '/read/articles/a_lookup/lookup') return ok(foundLookup);
      if (request.method === 'GET' && request.pathname === '/srs/notebook') return ok(emptyNotebook());
      if (request.method === 'POST' && request.pathname === '/read/articles/a_lookup/notebook') {
        addAttempts += 1;
        if (addAttempts === 1) {
          return ok({ added: [], failed: [{ word_id: 'w_00000001', code: 90003, message: 'upstream' }], total: 1, succeeded: 0 });
        }
        return ok({ added: ['w_00000001'], failed: [], total: 1, succeeded: 1 });
      }
      throw new Error('Unexpected request: ' + request.method + ' ' + request.pathname);
    });
    const { container } = renderLookup();
    tapWord(container, 'recommended');
    const dialog = await screen.findByRole('dialog', { name: 'recommended' });
    const addButton = await within(dialog).findByRole('button', { name: '加入生词本' });
    fireEvent.click(addButton);
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('加入生词本失败，请稍后再试');
    const retry = within(dialog).getByRole('button', { name: '加入生词本' });
    expect(retry).toBeEnabled();
    fireEvent.click(retry);
    expect(await within(dialog).findByRole('button', { name: '已加入生词本' })).toBeDisabled();
    expect(addAttempts).toBe(2);
    expect(within(dialog).queryByRole('alert')).not.toBeInTheDocument();
  });

  it('cancels a dragged press and does not query blank punctuation', async () => {
    const { requests } = installFetch((request) => {
      throw new Error('No lookup request was expected, got ' + request.pathname);
    });
    const { container } = renderLookup();
    const host = bodyHost(container, 'recommended');
    const start = pointFor('recommended');
    firePointer(host, 'pointerdown', start);
    firePointer(host, 'pointermove', { x: start.x + 40, y: start.y });
    firePointer(host, 'pointerup', { x: start.x + 40, y: start.y });
    expect(requests).toHaveLength(0);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    firePointer(host, 'pointerdown', { x: 320, y: 100 });
    firePointer(host, 'pointerup', { x: 320, y: 100 });
    expect(requests).toHaveLength(0);
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('opens a touch long-press once, suppresses the word menu, and does not double-query on release', async () => {
    const notFound: LookupResult = { form: 'She', word: null, matched: [], ambiguous: false, found: false };
    const { requests } = installFetch((request) => {
      if (request.pathname === '/read/articles/a_lookup/lookup') return ok(notFound);
      throw new Error('Unexpected request: ' + request.pathname);
    });
    const { container } = renderLookup();
    const host = bodyHost(container, 'She');
    const point = pointFor('She');
    firePointer(host, 'pointerdown', point, { pointerType: 'touch' });
    expect(requests).toHaveLength(0);
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 560));
    });
    expect(await screen.findByRole('dialog', { name: 'She' })).toBeInTheDocument();
    expect(requests).toHaveLength(1);
    expect(requests[0].body).toEqual({ form: 'She' });
    const menu = new MouseEvent('contextmenu', { bubbles: true, cancelable: true });
    host.dispatchEvent(menu);
    expect(menu.defaultPrevented).toBe(true);
    firePointer(host, 'pointerup', point, { pointerType: 'touch' });
    expect(requests).toHaveLength(1);
    expect(screen.getAllByRole('dialog')).toHaveLength(1);
  });
});
