import { render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import App from './App';
import { RouterProvider } from './router';
import { SessionProvider } from './session';
import { clone, testArticle } from './test/fixtures';
import { ok, readRequest } from './test/http';

const TOKEN = 'test-token-not-a-real-secret';
let requests: ReturnType<typeof readRequest>[] = [];

beforeEach(() => {
  requests = [];
  window.sessionStorage.clear();
  window.history.replaceState(null, '', '/reader/articles/a1?view=article');
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = readRequest(input, init, requests.length);
    requests.push(request);
    if (request.pathname === '/read/articles/a1') return ok(clone(testArticle));
    throw new Error(`Unexpected request: ${request.method} ${request.pathname}`);
  });
  vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
  vi.unstubAllGlobals();
  window.history.replaceState(null, '', '/reader/');
  document.title = '阅读画布';
});

function renderApp() {
  return render(
    <SessionProvider>
      <RouterProvider>
        <App />
      </RouterProvider>
    </SessionProvider>,
  );
}

describe('App article-only route', () => {
  it('renders the article view without the full reader chrome when signed in', async () => {
    window.sessionStorage.setItem('retain_reader.access_token', TOKEN);
    renderApp();

    expect(await screen.findByRole('heading', { level: 1, name: 'A Small Article' })).toBeVisible();
    expect(document.querySelector('.app-shell--article-reader')).not.toBeNull();
    expect(document.querySelector('.app-main--article-reader')).not.toBeNull();
    expect(document.querySelector('.article-reader-view')).not.toBeNull();
    // The shared 阅读画布 header, workbench and account controls do not belong on this view.
    expect(document.querySelector('.app-header')).toBeNull();
    expect(requests.map((request) => request.pathname)).toEqual(['/read/articles/a1']);
  });

  it('redirects an unauthenticated deep link to login while preserving ?view=article', async () => {
    renderApp();

    await waitFor(() => expect(window.location.pathname).toBe('/reader/login'));
    expect(window.location.search).toBe(
      `?next=${encodeURIComponent('/reader/articles/a1?view=article')}`,
    );
    expect(requests).toHaveLength(0);
  });
});
