import { act, renderHook } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SessionProvider } from '../session';
import { useCanvasEditor } from './useCanvasEditor';
import type { CanvasAnnotation, CanvasPayload } from '../types';
import { baseCanvas, clone } from '../test/fixtures';
import { deferred, makeResponse, ok, readRequest, type RecordedRequest } from '../test/http';

const TOKEN = 'test-token-not-a-real-secret';

const wrapper = ({ children }: { children: ReactNode }) =>
  // eslint-disable-next-line react/jsx-no-useless-fragment
  <SessionProvider>{children}</SessionProvider>;

function annotation(id: string): CanvasAnnotation {
  return {
    id,
    type: 'highlight',
    color: 'yellow',
    range: { para_idx: 0, sentence_idx: 0, char_start: 0, char_end: 5 },
  };
}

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

async function advance(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

describe('useCanvasEditor transport', () => {
  it('debounces edits, sends the authenticated PUT once and permits only one in flight', async () => {
    vi.useFakeTimers();
    const first = deferred<Response>();
    const second = deferred<Response>();
    let putCount = 0;
    const fetchMock = installFetch(() => {
      putCount += 1;
      return putCount === 1 ? first.promise : second.promise;
    });
    const initial = clone(baseCanvas);
    const { result } = renderHook(() => useCanvasEditor('a1', initial), { wrapper });

    await act(async () => {
      result.current.setAnnotations([annotation('one')]);
    });
    await advance(799);
    expect(fetchMock).not.toHaveBeenCalled();

    await advance(1);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(requests[0].method).toBe('PUT');
    expect(requests[0].pathname).toBe('/read/articles/a1/canvas');
    expect(requests[0].headers.authorization).toBe(`Bearer ${TOKEN}`);
    expect(requests[0].body).toMatchObject({
      base_version: 3,
      annotations: { items: [expect.objectContaining({ id: 'one' })] },
    });
    expect(result.current.state.phase).toBe('saving');

    // Another edit while the PUT is in flight is queued in React state but
    // must not cause a second concurrent request.
    await act(async () => {
      result.current.setAnnotations([annotation('one'), annotation('two')]);
    });
    await advance(5000);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await act(async () => {
      first.resolve(
        ok({ canvas_version: 4, updated_at: '2026-01-02T00:00:00.000Z' }),
      );
      await Promise.resolve();
    });
    expect(result.current.state.baseVersion).toBe(4);
    expect(result.current.state.phase).toBe('dirty');
    expect(result.current.state.dirty).toBe(true);
    expect(result.current.state.draft.annotations.items.map((item) => item.id)).toEqual([
      'one',
      'two',
    ]);

    await advance(800);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(requests[1].body).toMatchObject({ base_version: 4 });
    await act(async () => {
      second.resolve(
        ok({ canvas_version: 5, updated_at: '2026-01-03T00:00:00.000Z' }),
      );
      await Promise.resolve();
    });
    expect(result.current.state.phase).toBe('saved');
    expect(result.current.state.baseVersion).toBe(5);
  });

  it('pauses on 409, keeps the draft, and local overwrite PUTs the conflict version', async () => {
    vi.useFakeTimers();
    const server: CanvasPayload = {
      ...clone(baseCanvas),
      canvas_version: 9,
      updated_at: '2026-01-02T00:00:00.000Z',
      annotations: { version: 1, items: [] },
    };
    installFetch((request) => {
      if (request.pathname.endsWith('/canvas') && request.method === 'PUT' && requests.length === 1) {
        return makeResponse(server, { status: 409, code: 40901, message: '画布版本冲突' });
      }
      return ok({ canvas_version: 10, updated_at: '2026-01-03T00:00:00.000Z' });
    });
    const initial = clone(baseCanvas);
    const { result } = renderHook(() => useCanvasEditor('a1', initial), { wrapper });

    await act(async () => {
      result.current.setAnnotations([annotation('local')]);
    });
    await advance(800);
    expect(result.current.state.phase).toBe('conflict');
    expect(result.current.state.conflict?.canvas_version).toBe(9);
    expect(result.current.state.draft.annotations.items[0].id).toBe('local');
    expect(result.current.state.baseVersion).toBe(3);

    // No automatic retry while the conflict is unresolved.
    await advance(10000);
    expect(requests).toHaveLength(1);

    await act(async () => {
      result.current.overwriteWithLocal();
    });
    await advance(0);
    expect(requests).toHaveLength(2);
    expect(requests[1].method).toBe('PUT');
    expect(requests[1].body).toMatchObject({
      base_version: 9,
      annotations: { items: [expect.objectContaining({ id: 'local' })] },
    });
    expect(result.current.state.phase).toBe('saved');
    expect(result.current.state.baseVersion).toBe(10);
    expect(result.current.state.undoStack).toHaveLength(0);
  });

  it('load-server after a conflict adopts server state and never queues a PUT', async () => {
    vi.useFakeTimers();
    const server: CanvasPayload = {
      ...clone(baseCanvas),
      canvas_version: 9,
      annotations: { version: 1, items: [annotation('server')] },
    };
    installFetch(() =>
      makeResponse(server, { status: 409, code: 40901, message: '画布版本冲突' }),
    );
    const initial = clone(baseCanvas);
    const { result } = renderHook(() => useCanvasEditor('a1', initial), { wrapper });
    await act(async () => {
      result.current.setAnnotations([annotation('local')]);
    });
    await advance(800);
    expect(result.current.state.phase).toBe('conflict');

    await act(async () => {
      result.current.loadServerVersion();
    });
    await advance(5000);
    expect(result.current.state.phase).toBe('idle');
    expect(result.current.state.dirty).toBe(false);
    expect(result.current.state.baseVersion).toBe(9);
    expect(result.current.state.draft.annotations.items[0].id).toBe('server');
    expect(requests).toHaveLength(1);
  });

  it('keeps local draft on a failed PUT and retries only after an explicit retry', async () => {
    vi.useFakeTimers();
    let calls = 0;
    installFetch(() => {
      calls += 1;
      if (calls === 1) {
        return makeResponse(undefined, {
          status: 503,
          code: 50301,
          message: '阅读服务暂时不可用。',
        });
      }
      return ok({ canvas_version: 4, updated_at: '2026-01-02T00:00:00.000Z' });
    });
    const initial = clone(baseCanvas);
    const { result } = renderHook(() => useCanvasEditor('a1', initial), { wrapper });
    await act(async () => {
      result.current.setAnnotations([annotation('local')]);
    });
    await advance(800);
    expect(result.current.state.phase).toBe('error');
    expect(result.current.state.error).toContain('阅读服务暂时不可用');
    expect(result.current.state.draft.annotations.items[0].id).toBe('local');

    await advance(5000);
    expect(requests).toHaveLength(1);

    await act(async () => {
      result.current.retrySave();
    });
    await advance(0);
    expect(requests).toHaveLength(2);
    expect(result.current.state.phase).toBe('saved');
    expect(result.current.state.baseVersion).toBe(4);
  });

  it('a 409 without a payload refreshes the authoritative canvas before pausing', async () => {
    vi.useFakeTimers();
    const server: CanvasPayload = {
      ...clone(baseCanvas),
      canvas_version: 9,
      annotations: { version: 1, items: [annotation('server')] },
    };
    installFetch((request) => {
      if (request.method === 'PUT') {
        return makeResponse(undefined, { status: 409, code: 40901, message: '画布版本冲突' });
      }
      expect(request.method).toBe('GET');
      expect(request.pathname).toBe('/read/articles/a1/canvas');
      return ok(server);
    });
    const initial = clone(baseCanvas);
    const { result } = renderHook(() => useCanvasEditor('a1', initial), { wrapper });
    await act(async () => {
      result.current.setAnnotations([annotation('local')]);
    });
    await advance(800);
    expect(requests.map((request) => request.method)).toEqual(['PUT', 'GET']);
    expect(result.current.state.phase).toBe('conflict');
    expect(result.current.state.conflict?.canvas_version).toBe(9);
    expect(result.current.state.draft.annotations.items[0].id).toBe('local');
  });

  it('clears the pending debounce timer when unmounted', async () => {
    vi.useFakeTimers();
    installFetch(() => ok({ canvas_version: 4, updated_at: '2026-01-02T00:00:00.000Z' }));
    const initial = clone(baseCanvas);
    const { result, unmount } = renderHook(() => useCanvasEditor('a1', initial), { wrapper });
    await act(async () => {
      result.current.setAnnotations([annotation('local')]);
    });
    unmount();
    await advance(5000);
    expect(requests).toHaveLength(0);
  });
});
