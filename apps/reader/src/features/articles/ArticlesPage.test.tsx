import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SessionProvider } from '../../session';
import { RouterProvider } from '../../router';
import { ArticlesPage } from './ArticlesPage';
import { ok, readRequest, type RecordedRequest } from '../../test/http';
import type { ArticleListData, ArticleListItem } from '../../types';

const TOKEN = 'test-token-not-a-real-secret';

function articleItem(uid: string, level = 'B1'): ArticleListItem {
  return {
    article_uid: uid,
    title: `Article ${uid}`,
    level,
    word_count: 100,
    readability: 'good',
    has_canvas: false,
  };
}

let requests: RecordedRequest[] = [];

beforeEach(() => {
  requests = [];
  window.sessionStorage.clear();
  window.sessionStorage.setItem('retain_reader.access_token', TOKEN);
});

afterEach(() => {
  vi.unstubAllGlobals();
});

function installListFetch(total = 1) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = readRequest(input, init, requests.length);
    requests.push(request);
    const page = Number(new URL(request.url).searchParams.get('page') ?? '1');
    const data: ArticleListData = {
      items: [articleItem('a1')],
      total,
      page,
      page_size: 20,
    };
    return ok(data);
  });
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

function renderPage() {
  return render(
    <SessionProvider>
      <RouterProvider>
        <ArticlesPage />
      </RouterProvider>
    </SessionProvider>,
  );
}

function lastSearchParams() {
  const last = requests[requests.length - 1];
  return new URL(last.url).searchParams;
}

describe('ArticlesPage level filter', () => {
  it('uses a select with 全部等级 and the four level values instead of a free-text input', async () => {
    installListFetch();
    renderPage();
    await screen.findByText('Article a1');

    const levelSelect = screen.getByLabelText('等级筛选（可选）');
    expect(levelSelect.tagName).toBe('SELECT');
    expect(levelSelect).toHaveAttribute('id', 'articles-level');
    const options = Array.from(levelSelect.querySelectorAll('option')).map((option) => ({
      value: option.getAttribute('value'),
      label: option.textContent,
    }));
    expect(options).toEqual([
      { value: '', label: '全部等级' },
      { value: 'easy', label: 'easy' },
      { value: 'moderate', label: 'moderate' },
      { value: 'challenging', label: 'challenging' },
      { value: 'hard', label: 'hard' },
    ]);
    expect(screen.queryByPlaceholderText('例如 A2')).not.toBeInTheDocument();
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument();

    // The initial request has no level filter.
    expect(lastSearchParams().has('level')).toBe(false);
    const request = requests[0];
    expect(request.pathname).toBe('/read/articles');
    expect(request.headers.authorization).toBe(`Bearer ${TOKEN}`);
    expect(request.search).toBe('?page=1&page_size=20&sort=recommended');
  });

  it('applies the selected level on submit, resets page to 1, and clear-filter removes it', async () => {
    installListFetch(40);
    renderPage();
    await screen.findByText('Article a1');

    // Move to page 2 first so the apply-filter reset to page 1 is observable.
    fireEvent.click(screen.getByRole('button', { name: '下一页 →' }));
    await waitFor(() => expect(lastSearchParams().get('page')).toBe('2'));

    const levelSelect = screen.getByLabelText('等级筛选（可选）') as HTMLSelectElement;
    const beforeChange = requests.length;
    fireEvent.change(levelSelect, { target: { value: 'challenging' } });
    expect(levelSelect.value).toBe('challenging');
    // Changing the draft alone must not trigger a request.
    expect(requests).toHaveLength(beforeChange);
    expect(screen.getByRole('button', { name: '清除筛选' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '筛选' }));
    await waitFor(() => {
      expect(lastSearchParams().get('level')).toBe('challenging');
      expect(lastSearchParams().get('page')).toBe('1');
    });
    const applied = requests[requests.length - 1];
    expect(applied.method).toBe('GET');
    expect(new URL(applied.url).search).toBe(
      '?page=1&page_size=20&sort=recommended&level=challenging',
    );
    expect(lastSearchParams().get('page_size')).toBe('20');
    expect(lastSearchParams().get('sort')).toBe('recommended');

    // Clearing puts the draft/select back to 全部等级 and drops the URL param.
    fireEvent.click(screen.getByRole('button', { name: '清除筛选' }));
    await waitFor(() => {
      expect(lastSearchParams().has('level')).toBe(false);
      expect(lastSearchParams().get('page')).toBe('1');
    });
    expect(levelSelect.value).toBe('');
    expect(screen.queryByRole('button', { name: '清除筛选' })).not.toBeInTheDocument();
  });
});
