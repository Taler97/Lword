import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { RouterProvider } from '../../router';
import { SessionProvider } from '../../session';
import { ArticleReaderPage } from './ArticleReaderPage';
import { clone, testArticle } from '../../test/fixtures';
import { apiFailure, deferred, ok, readRequest, type RecordedRequest } from '../../test/http';

const TOKEN = 'test-token-not-a-real-secret';
let requests: RecordedRequest[] = [];

beforeEach(() => {
  requests = [];
  window.sessionStorage.clear();
  window.sessionStorage.setItem('retain_reader.access_token', TOKEN);
  window.history.replaceState(null, '', '/reader/articles/a1?view=article');
});

afterEach(() => {
  vi.unstubAllGlobals();
  window.history.replaceState(null, '', '/reader/');
  document.title = '阅读画布';
});

function installFetch(responder: (request: RecordedRequest) => Response | Promise<Response>) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = readRequest(input, init, requests.length);
    requests.push(request);
    return responder(request);
  });
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

function renderPage(uid = 'a1') {
  return render(
    <SessionProvider>
      <RouterProvider>
        <ArticleReaderPage articleUid={uid} />
      </RouterProvider>
    </SessionProvider>,
  );
}

describe('ArticleReaderPage', () => {
  it('loads only the article and renders the complete text without the canvas or grammar layers', async () => {
    const pending = deferred<Response>();
    installFetch(() => pending.promise);
    renderPage();

    expect(screen.getByRole('status')).toHaveTextContent('正在加载文章…');
    expect(requests).toHaveLength(1);
    expect(requests[0]).toMatchObject({
      method: 'GET',
      pathname: '/read/articles/a1',
      headers: { authorization: `Bearer ${TOKEN}` },
    });

    await act(async () => {
      pending.resolve(ok(testArticle));
      await pending.promise;
    });

    expect(await screen.findByRole('heading', { level: 1, name: 'A Small Article' })).toBeVisible();
    expect(screen.getByText('Alpha one jumps over.')).toBeVisible();
    expect(screen.getByText('Beta two is here.')).toBeVisible();
    expect(screen.getByText('Gamma three is last.')).toBeVisible();
    expect(screen.getByText('2 段')).toBeVisible();
    expect(screen.getByText('9 词')).toBeVisible();
    expect(screen.getByText('约 1 分钟')).toBeVisible();
    expect(screen.getByText('Reader Test')).toBeVisible();
    expect(screen.getByRole('progressbar', { name: '全文阅读进度' })).toHaveAttribute('aria-valuenow', '0');
    expect(screen.getByRole('link', { name: /完整阅读器/ })).toHaveAttribute('href', '/reader/articles/a1');
    expect(document.title).toBe('A Small Article · 阅读画布');
    expect(document.querySelectorAll('[data-para]')).toHaveLength(2);
    expect(document.querySelectorAll('[data-sentence]')).toHaveLength(3);
    // This view never mounts the three-resource reader: no canvas, no grammar, no writes.
    expect(requests).toHaveLength(1);
    expect(requests.every((request) => request.method === 'GET')).toBe(true);
  });

  it('keeps the failure message, then retries the same article successfully', async () => {
    let attempt = 0;
    installFetch(() => {
      attempt += 1;
      return attempt === 1
        ? apiFailure('文章暂时找不到', { status: 503, code: 50300 })
        : ok(clone(testArticle));
    });
    renderPage();

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('文章没有加载出来');
    expect(alert).toHaveTextContent('文章暂时找不到');
    expect(screen.queryByText('Alpha one jumps over.')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '再试一次' }));
    expect(await screen.findByRole('heading', { level: 1, name: 'A Small Article' })).toBeVisible();
    expect(requests).toHaveLength(2);
    expect(requests.map((request) => request.pathname)).toEqual(['/read/articles/a1', '/read/articles/a1']);
  });

  it('aborts the pending article request when the page unmounts', () => {
    const pending = deferred<Response>();
    installFetch(() => pending.promise);
    const view = renderPage();
    expect(requests[0].signal).not.toBeNull();
    expect(requests[0].signal?.aborted).toBe(false);

    view.unmount();
    expect(requests[0].signal?.aborted).toBe(true);
  });

  it('shows an empty title fallback without inventing a word count in the heading', async () => {
    installFetch(() =>
      ok({
        ...clone(testArticle),
        title: '',
        level: null,
        word_count: 0,
        author: null,
      }),
    );
    renderPage();

    expect(await screen.findByRole('heading', { level: 1, name: '未命名文章' })).toBeVisible();
    expect(screen.getByText('未分级')).toBeVisible();
    expect(screen.getByText('约 1 分钟')).toBeVisible();
  });
});
