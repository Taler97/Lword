import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SessionProvider } from '../../session';
import { RouterProvider } from '../../router';
import { ReaderWorkspace } from './ReaderWorkspace';
import { ReaderPage } from './ReaderPage';
import {
  baseCanvas,
  clone,
  firstGrammarItem,
  firstGrammarLayer,
  firstSentenceAnchor,
  testArticle,
} from '../../test/fixtures';
import { ok, readRequest, type RecordedRequest } from '../../test/http';
import type { GrammarLayer } from '../../types';

const noop = vi.fn(async () => {});

// jsdom has no layout engine; Range geometry APIs are missing while the real
// browser has them. The reading shell/grammar tests only need the calls to be
// safe (no overlay shapes are asserted from layout).
if (typeof Range !== 'undefined' && !Range.prototype.getClientRects) {
  Range.prototype.getClientRects = (() => [] as unknown as DOMRectList) as typeof Range.prototype.getClientRects;
  Range.prototype.getBoundingClientRect = (() => new DOMRect(0, 0, 0, 0)) as typeof Range.prototype.getBoundingClientRect;
}

beforeEach(() => {
  window.sessionStorage.setItem('retain_reader.access_token', 'hook-test-token');
});

afterEach(() => {
  vi.unstubAllGlobals();
});

function renderWorkspace(
  overrides: Partial<React.ComponentProps<typeof ReaderWorkspace>> = {},
) {
  const props: React.ComponentProps<typeof ReaderWorkspace> = {
    article: testArticle,
    canvas: { status: 'ready', data: clone(baseCanvas), error: null },
    retryCanvas: noop,
    grammar: { status: 'error', data: null, error: '语法服务不可用。' },
    parseState: { status: 'idle', error: null, target: null },
    deletingId: null,
    deleteError: null,
    retryGrammar: noop,
    requestParse: noop,
    retryParse: noop,
    clearParseError: vi.fn(),
    clearDeleteError: vi.fn(),
    deleteItem: vi.fn(async () => true),
    ...overrides,
  };
  return {
    props,
    ...render(
      <SessionProvider>
        <ReaderWorkspace {...props} />
      </SessionProvider>,
    ),
  };
}

describe('ReaderWorkspace', () => {
  it('still shows real L0 paragraphs/sentences and usable L1 when grammar loading fails', () => {
    renderWorkspace();
    expect(screen.getByText('Alpha one jumps over.')).toBeInTheDocument();
    expect(document.querySelectorAll('[data-para]')).toHaveLength(2);
    expect(document.querySelectorAll('[data-sentence]')).toHaveLength(3);
    expect(document.querySelectorAll('[data-l0-body]')).toHaveLength(3);
    expect(document.querySelector('[data-para="0"]')).toContainElement(
      screen.getByText('Beta two is here.'),
    );

    expect(screen.getByRole('alert')).toHaveTextContent('语法标注加载失败');
    expect(screen.getByRole('button', { name: '重新加载语法' })).toBeEnabled();
    expect(screen.getByTestId('l1-overlay')).toBeInTheDocument();
    // The empty L2 SVG may exist, but a failed grammar load must contribute no
    // grammar shapes on top of the still-readable text.
    expect(
      screen.getByTestId('l2-overlay').querySelectorAll('[data-item-id]'),
    ).toHaveLength(0);
    // L1's local save state is still ready and normal when L2 failed.
    expect(screen.getByTestId('save-status')).toHaveTextContent('已与服务器同步');
    expect(screen.getByTestId('canvas-version')).toHaveTextContent('画布版本 v3');
    expect(screen.getByRole('button', { name: '高亮所选' })).toBeDisabled();
  });

  it('shows both overlays by default and hides them independently', () => {
    renderWorkspace({
      grammar: {
        status: 'ready',
        data: {
          version: 1,
          parser_version: 'p',
          items: [],
          stale_item_count: 0,
        },
        error: null,
      },
    });
    const l1 = screen.getByRole('checkbox', { name: 'L1 我的标注' });
    const l2 = screen.getByRole('checkbox', { name: 'L2 AI 语法' });
    expect(l1).toBeChecked();
    expect(l2).toBeChecked();
    expect(screen.getByTestId('l1-overlay')).toBeInTheDocument();
    expect(screen.getByTestId('l2-overlay')).toBeInTheDocument();

    fireEvent.click(l1);
    expect(l1).not.toBeChecked();
    expect(screen.queryByTestId('l1-overlay')).not.toBeInTheDocument();
    expect(screen.getByTestId('l2-overlay')).toBeInTheDocument();

    fireEvent.click(l2);
    expect(screen.queryByTestId('l2-overlay')).not.toBeInTheDocument();
  });

  it('renders both layer panels for keyboard and assistive-technology users', () => {
    renderWorkspace();
    expect(screen.getByRole('heading', { level: 2, name: '语法拆解' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 2, name: '我的标注' })).toBeInTheDocument();
  });

  it('keeps the reading shell and L2 layer while the canvas is loading', () => {
    const { props, rerender } = renderWorkspace({
      canvas: { status: 'loading', data: null, error: null },
      grammar: { status: 'ready', data: clone(firstGrammarLayer), error: null },
    });
    expect(screen.getByText('正在载入画布（L1）… 正文已可先阅读。')).toBeInTheDocument();
    expect(screen.getByText('Alpha one jumps over.')).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 2, name: '语法拆解' })).toBeInTheDocument();
    expect(screen.getByTestId('l2-overlay')).toBeInTheDocument();
    expect(screen.getByText('第一项翻译')).toBeInTheDocument();
    expect(screen.queryByRole('checkbox', { name: 'L1 我的标注' })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { level: 2, name: '我的标注' })).not.toBeInTheDocument();

    rerender(
      <SessionProvider>
        <ReaderWorkspace
          {...props}
          canvas={{ status: 'ready', data: clone(baseCanvas), error: null }}
        />
      </SessionProvider>,
    );
    expect(screen.queryByText('正在载入画布（L1）… 正文已可先阅读。')).not.toBeInTheDocument();
    expect(screen.getByRole('checkbox', { name: 'L1 我的标注' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 2, name: '我的标注' })).toBeInTheDocument();
    expect(screen.getByText('第一项翻译')).toBeInTheDocument();
  });
});

describe('ReaderPage reading shell', () => {
  it('keeps grammar/selection working when the canvas fails, then mounts L1 after retry', async () => {
    const requests: RecordedRequest[] = [];
    let canvasFails = true;
    const parsedLayer: GrammarLayer = {
      ...clone(firstGrammarLayer),
      items: [
        {
          ...clone(firstGrammarItem),
          item_id: 'g-parse-1',
          translation_zh: '解析后的翻译',
        },
      ],
    };
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const request = readRequest(input, init, requests.length);
        requests.push(request);
        if (request.pathname === '/read/articles/a1') return ok(testArticle);
        if (request.pathname === '/read/articles/a1/grammar' && request.method === 'GET') {
          return ok(clone(firstGrammarLayer));
        }
        if (
          request.pathname === '/read/articles/a1/grammar/parse' &&
          request.method === 'POST'
        ) {
          return ok(parsedLayer);
        }
        if (request.pathname === '/read/articles/a1/canvas' && request.method === 'GET') {
          if (canvasFails) {
            return new Response(
              JSON.stringify({
                code: 50301,
                message: '画布服务暂时不可用。',
                data: null,
                details: null,
              }),
              { status: 503, headers: { 'Content-Type': 'application/json' } },
            );
          }
          return ok(clone(baseCanvas));
        }
        throw new Error(`Unexpected request: ${request.method} ${request.pathname}`);
      }),
    );

    render(
      <SessionProvider>
        <RouterProvider>
          <ReaderPage articleUid="a1" />
        </RouterProvider>
      </SessionProvider>,
    );

    // Article loads, grammar is ready, canvas GET fails: the reading shell stays.
    await waitFor(() =>
      expect(screen.getByRole('button', { name: '重试加载画布' })).toBeInTheDocument(),
    );
    expect(screen.getByRole('heading', { level: 1, name: 'A Small Article' })).toBeInTheDocument();
    expect(screen.getByText(/画布加载失败：画布服务暂时不可用/)).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 2, name: '语法拆解' })).toBeInTheDocument();
    expect(screen.getByText('第一项翻译')).toBeInTheDocument();
    expect(screen.queryByRole('checkbox', { name: 'L1 我的标注' })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { level: 2, name: '我的标注' })).not.toBeInTheDocument();

    // Select the first real sentence in the DOM, then analyze it from the shell.
    const sentence = screen.getByText('Alpha one jumps over.');
    const textNode = sentence.firstChild as Text;
    const range = document.createRange();
    range.setStart(textNode, 0);
    range.setEnd(textNode, textNode.data.length);
    const nativeSelection = window.getSelection();
    expect(nativeSelection).not.toBeNull();
    nativeSelection!.removeAllRanges();
    nativeSelection!.addRange(range);
    fireEvent.mouseUp(sentence);

    const parseButton = await screen.findByRole('button', { name: '拆分语法' });
    expect(parseButton).toBeEnabled();
    fireEvent.click(parseButton);

    await waitFor(() =>
      expect(requests.some((request) => request.method === 'POST')).toBe(true),
    );
    const parseRequest = requests.find((request) => request.method === 'POST')!;
    expect(parseRequest.pathname).toBe('/read/articles/a1/grammar/parse');
    expect(parseRequest.headers.authorization).toBe('Bearer hook-test-token');
    expect(parseRequest.body).toMatchObject({
      text: 'Alpha one jumps over.',
      anchor: firstSentenceAnchor,
    });
    await waitFor(() => expect(screen.getByText('解析后的翻译')).toBeInTheDocument());
    expect(screen.queryByText('第一项翻译')).not.toBeInTheDocument();

    // Retry succeeds: the canvas layer mounts and shows the L1 toolbar/panel.
    canvasFails = false;
    fireEvent.click(screen.getByRole('button', { name: '重试加载画布' }));
    await waitFor(() =>
      expect(screen.getByRole('checkbox', { name: 'L1 我的标注' })).toBeInTheDocument(),
    );
    expect(screen.getByRole('checkbox', { name: 'L2 AI 语法' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 2, name: '我的标注' })).toBeInTheDocument();
    expect(screen.getByTestId('canvas-version')).toHaveTextContent('画布版本 v3');
    expect(screen.queryByText(/画布加载失败/)).not.toBeInTheDocument();
    // The grammar result survives the canvas layer mounting.
    expect(screen.getByText('解析后的翻译')).toBeInTheDocument();
    expect(screen.getByTestId('l1-overlay')).toBeInTheDocument();
    // Neither the failure nor the retry may write a canvas PUT.
    expect(requests.some((request) => request.method === 'PUT')).toBe(false);
    const canvasGets = requests.filter(
      (request) =>
        request.method === 'GET' && request.pathname === '/read/articles/a1/canvas',
    );
    expect(canvasGets).toHaveLength(2);
  });
});
