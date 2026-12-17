import { act, renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SessionProvider } from '../session';
import { useReaderResources } from './useReaderResources';
import type { NormalizedSelection } from '../domain/anchor';
import type { ArticleBody, GrammarAnchor, GrammarLayer } from '../types';
import {
  baseCanvas,
  clone,
  firstGrammarLayer,
  firstParagraphAnchor,
  firstSentenceAnchor,
  testArticle,
} from '../test/fixtures';
import {
  apiFailure,
  deferred,
  makeResponse,
  ok,
  readRequest,
  type RecordedRequest,
} from '../test/http';

const TOKEN = 'test-token-not-a-real-secret';

const wrapper = ({ children }: { children: ReactNode }) => (
  <SessionProvider>{children}</SessionProvider>
);

let requests: RecordedRequest[] = [];

beforeEach(() => {
  requests = [];
  window.sessionStorage.clear();
  window.sessionStorage.setItem('retain_reader.access_token', TOKEN);
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

function installFetch(
  responder: (request: RecordedRequest) => Response | Promise<Response>,
) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = readRequest(input, init, requests.length);
    requests.push(request);
    return responder(request);
  });
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

const paragraphSelection: NormalizedSelection = {
  kind: 'paragraph',
  anchor: firstParagraphAnchor,
  text: 'THIS IS NOT WHAT SHOULD BE SENT',
  wasWhole: true,
};

const sentenceSelection: NormalizedSelection = {
  kind: 'sentence',
  anchor: firstSentenceAnchor,
  text: 'THIS IS NOT WHAT SHOULD BE SENT',
  wasWhole: true,
};

function fixtureResponder(request: RecordedRequest): Response {
  if (request.pathname === '/read/articles/a1') return ok(testArticle);
  if (request.pathname === '/read/articles/a1/canvas') return ok(clone(baseCanvas));
  if (request.pathname === '/read/articles/a1/grammar') return ok(clone(firstGrammarLayer));
  throw new Error(`Unexpected request: ${request.method} ${request.pathname}`);
}

function replacementLayer(): GrammarLayer {
  const layer = clone(firstGrammarLayer);
  layer.items = [
    {
      ...layer.items[0],
      item_id: 'g-replacement',
      translation_zh: '替换后的翻译',
    },
  ];
  return layer;
}

function posts() {
  return requests.filter((request) => request.method === 'POST');
}

describe('useReaderResources loading', () => {
  it('starts article, canvas and grammar GETs in parallel with auth; grammar failure does not block article or L1', async () => {
    const grammarDeferred = deferred<Response>();
    const fetchMock = installFetch((request) => {
      if (request.pathname.endsWith('/grammar')) return grammarDeferred.promise;
      return fixtureResponder(request);
    });
    const { result } = renderHook(() => useReaderResources('a1'), { wrapper });

    expect(fetchMock).toHaveBeenCalledTimes(3);
    expect(requests.map((request) => request.method)).toEqual(['GET', 'GET', 'GET']);
    expect(requests.map((request) => request.pathname).sort()).toEqual([
      '/read/articles/a1',
      '/read/articles/a1/canvas',
      '/read/articles/a1/grammar',
    ]);
    for (const request of requests) {
      expect(request.headers.authorization).toBe(`Bearer ${TOKEN}`);
    }

    await waitFor(() => {
      expect(result.current.article.status).toBe('ready');
      expect(result.current.canvas.status).toBe('ready');
    });
    // Grammar is still pending, yet article and L1 canvas are already usable.
    expect(result.current.grammar.status).toBe('loading');
    expect(result.current.article.data?.title).toBe('A Small Article');
    expect(result.current.canvas.data?.canvas_version).toBe(3);

    await act(async () => {
      grammarDeferred.resolve(
        makeResponse(undefined, {
          status: 503,
          code: 50301,
          message: '语法服务暂时不可用。',
        }),
      );
      await Promise.resolve();
    });
    expect(result.current.article.status).toBe('ready');
    expect(result.current.canvas.status).toBe('ready');
    expect(result.current.grammar.status).toBe('error');
    expect(result.current.grammar.data).toBeNull();
    expect(result.current.grammar.error).toContain('语法服务暂时不可用');
    expect(posts()).toHaveLength(0);
  });
});

describe('useReaderResources parsing', () => {
  it('rebuilds exact text from the body, POSTs {text, anchor}, and replaces the whole layer', async () => {
    const nextLayer = replacementLayer();
    installFetch((request) => {
      if (request.method === 'POST') {
        expect(request.pathname).toBe('/read/articles/a1/grammar/parse');
        return ok(nextLayer);
      }
      return fixtureResponder(request);
    });
    const { result } = renderHook(() => useReaderResources('a1'), { wrapper });
    await waitFor(() => expect(result.current.grammar.status).toBe('ready'));

    await act(async () => {
      await result.current.requestParse(paragraphSelection);
    });

    expect(posts()).toHaveLength(1);
    expect(posts()[0].headers.authorization).toBe(`Bearer ${TOKEN}`);
    expect(posts()[0].body).toEqual({
      text: 'Alpha one jumps over.Beta two is here.',
      anchor: firstParagraphAnchor,
    });
    expect(result.current.grammar.status).toBe('ready');
    expect(result.current.grammar.data).toEqual(nextLayer);
    expect(result.current.grammar.data?.items.map((item) => item.item_id)).toEqual([
      'g-replacement',
    ]);
    expect(result.current.parseState).toEqual({ status: 'idle', error: null, target: null });
    expect(requests.some((request) => request.method === 'PUT')).toBe(false);
    expect(requests.filter((request) => request.pathname.endsWith('/canvas'))).toHaveLength(1);
  });

  it('marks the request parsing, disables a second request via single-flight, then resolves', async () => {
    const pendingParse = deferred<Response>();
    const nextLayer = replacementLayer();
    installFetch((request) => {
      if (request.method === 'POST') return pendingParse.promise;
      return fixtureResponder(request);
    });
    const { result } = renderHook(() => useReaderResources('a1'), { wrapper });
    await waitFor(() => expect(result.current.grammar.status).toBe('ready'));
    await waitFor(() => expect(result.current.article.status).toBe('ready'));

    let inFlight!: Promise<void>;
    act(() => {
      inFlight = result.current.requestParse(sentenceSelection);
    });
    expect(result.current.parseState.status).toBe('parsing');
    expect(result.current.parseState.target).toEqual(sentenceSelection);
    expect(posts()).toHaveLength(1);

    // The UI disables the button; the hook itself is also single-flight.
    await act(async () => {
      await result.current.requestParse(sentenceSelection);
    });
    expect(posts()).toHaveLength(1);
    expect(result.current.parseState.status).toBe('parsing');

    await act(async () => {
      pendingParse.resolve(ok(nextLayer));
      await inFlight;
    });
    expect(result.current.parseState.status).toBe('idle');
    expect(result.current.grammar.data?.items[0].translation_zh).toBe('替换后的翻译');
    expect(posts()).toHaveLength(1);
  });

  it('keeps the old layer and exposes a retry target when parse fails; retry succeeds', async () => {
    let parseCalls = 0;
    const nextLayer = replacementLayer();
    installFetch((request) => {
      if (request.method === 'POST') {
        parseCalls += 1;
        if (parseCalls === 1) {
          return apiFailure('模型暂时不可用，请稍后再试。', { status: 502, code: 50201 });
        }
        return ok(nextLayer);
      }
      return fixtureResponder(request);
    });
    const { result } = renderHook(() => useReaderResources('a1'), { wrapper });
    await waitFor(() => expect(result.current.grammar.status).toBe('ready'));

    await act(async () => {
      await result.current.requestParse(paragraphSelection);
    });
    expect(result.current.parseState.status).toBe('error');
    expect(result.current.parseState.error).toContain('模型暂时不可用');
    expect(result.current.parseState.target).toEqual(paragraphSelection);
    // The previously rendered L2 remains intact, including its data object.
    expect(result.current.grammar.status).toBe('ready');
    expect(result.current.grammar.data).toEqual(firstGrammarLayer);
    expect(requests.some((request) => request.method === 'PUT')).toBe(false);

    await act(async () => {
      await result.current.retryParse();
    });
    expect(posts()).toHaveLength(2);
    expect(result.current.parseState.status).toBe('idle');
    expect(result.current.grammar.data).toEqual(nextLayer);
  });

  it('shows a timeout at 30s, aborts the POST, keeps the old layer and allows retry', async () => {
    vi.useFakeTimers();
    const parseSignals: (AbortSignal | null)[] = [];
    const nextLayer = replacementLayer();
    let parseCall = 0;
    installFetch((request) => {
      if (request.method === 'POST') {
        parseCall += 1;
        parseSignals.push(request.signal);
        if (parseCall === 1) {
          return new Promise<Response>((_resolve, reject) => {
            request.signal?.addEventListener('abort', () => {
              reject(new DOMException('The operation was aborted.', 'AbortError'));
            });
          });
        }
        return ok(nextLayer);
      }
      return fixtureResponder(request);
    });

    const { result } = renderHook(() => useReaderResources('a1'), { wrapper });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(result.current.article.status).toBe('ready');
    expect(result.current.canvas.status).toBe('ready');
    expect(result.current.grammar.status).toBe('ready');

    let parsePromise!: Promise<void>;
    act(() => {
      parsePromise = result.current.requestParse(sentenceSelection);
    });
    expect(result.current.parseState.status).toBe('parsing');
    const firstSignal = parseSignals[0] ?? null;
    expect(firstSignal).not.toBeNull();
    expect(firstSignal?.aborted).toBe(false);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(29_999);
    });
    expect(result.current.parseState.status).toBe('parsing');
    expect(firstSignal?.aborted).toBe(false);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
      await parsePromise;
    });
    expect(firstSignal?.aborted).toBe(true);
    expect(result.current.parseState.status).toBe('error');
    expect(result.current.parseState.error).toContain('30 秒');
    expect(result.current.parseState.target).toEqual(sentenceSelection);
    expect(result.current.grammar.data).toEqual(firstGrammarLayer);

    // Retry is an explicit user action with a fresh request, not an automatic
    // timer retry.
    await act(async () => {
      await result.current.retryParse();
    });
    expect(posts()).toHaveLength(2);
    expect(result.current.grammar.data).toEqual(nextLayer);
    expect(parseSignals[1]?.aborted).toBe(false);
  });

  it('rejects empty/cross-paragraph selections and 2001-character text locally without a POST', async () => {
    const longText = 'a'.repeat(2001);
    const longBody: ArticleBody = {
      version: 1,
      paragraphs: [{ sentences: [{ text: longText }] }],
    };
    const longArticle = { ...testArticle, body: longBody };
    const longAnchor: GrammarAnchor = {
      start: { para_idx: 0, sentence_idx: 0, offset: 0 },
      end: { para_idx: 0, sentence_idx: 0, offset: longText.length },
    };
    installFetch((request) => {
      if (request.pathname === '/read/articles/a1') return ok(longArticle);
      return fixtureResponder(request);
    });
    const { result } = renderHook(() => useReaderResources('a1'), { wrapper });
    await waitFor(() => expect(result.current.article.status).toBe('ready'));
    await waitFor(() => expect(result.current.grammar.status).toBe('ready'));

    await act(async () => {
      await result.current.requestParse({ kind: 'empty' });
    });
    expect(result.current.parseState.status).toBe('error');
    expect(result.current.parseState.error).toContain('选区为空');

    await act(async () => {
      await result.current.requestParse({
        kind: 'cross-paragraph',
        message: '暂不支持跨段推理，请只选择同一段内的一整句或整段。',
      });
    });
    expect(result.current.parseState.error).toContain('跨段');

    await act(async () => {
      await result.current.requestParse({
        kind: 'sentence',
        anchor: longAnchor,
        text: '',
        wasWhole: true,
      });
    });
    expect(result.current.parseState.status).toBe('error');
    expect(result.current.parseState.error).toContain('2001/2000');
    expect(result.current.parseState.target).toBeNull();
    expect(posts()).toHaveLength(0);
    expect(result.current.grammar.data).toEqual(firstGrammarLayer);
  });
});

describe('useReaderResources deleting grammar items', () => {
  it('DELETEs the item, replaces the returned layer, and clears the deleting state', async () => {
    const nextLayer: GrammarLayer = {
      ...clone(firstGrammarLayer),
      items: [],
      stale_item_count: 0,
    };
    installFetch((request) => {
      if (request.method === 'DELETE') return ok(nextLayer);
      return fixtureResponder(request);
    });
    const { result } = renderHook(() => useReaderResources('a1'), { wrapper });
    await waitFor(() => expect(result.current.grammar.status).toBe('ready'));

    let outcome = false;
    await act(async () => {
      outcome = await result.current.deleteItem('g1');
    });
    expect(outcome).toBe(true);
    const deletion = requests.at(-1);
    expect(deletion?.method).toBe('DELETE');
    expect(deletion?.pathname).toBe('/read/articles/a1/grammar/items/g1');
    expect(result.current.grammar.data).toEqual(nextLayer);
    expect(result.current.deletingId).toBeNull();
    expect(result.current.deleteError).toBeNull();
    expect(requests.some((request) => request.method === 'PUT')).toBe(false);
  });

  it('keeps the old layer on a delete failure and reports the error; dismiss clears it', async () => {
    installFetch((request) => {
      if (request.method === 'DELETE') {
        return apiFailure('这条语法项已经被删除。', { status: 404, code: 40401 });
      }
      return fixtureResponder(request);
    });
    const { result } = renderHook(() => useReaderResources('a1'), { wrapper });
    await waitFor(() => expect(result.current.grammar.status).toBe('ready'));

    let outcome = true;
    await act(async () => {
      outcome = await result.current.deleteItem('g1');
    });
    expect(outcome).toBe(false);
    expect(result.current.grammar.data).toEqual(firstGrammarLayer);
    expect(result.current.deleteError).toContain('这条语法项已经被删除');
    expect(result.current.deletingId).toBeNull();

    act(() => result.current.clearDeleteError());
    expect(result.current.deleteError).toBeNull();
  });
});
