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
      await Promise.resolve();
      await Promise.resolve();
    });
    // The in-flight edit survives: once the first PUT succeeds, the newer
    // revision is sent immediately as a serial trailing PUT.
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(requests[1].method).toBe('PUT');
    expect(requests[1].body).toMatchObject({
      base_version: 4,
      annotations: {
        items: [expect.objectContaining({ id: 'one' }), expect.objectContaining({ id: 'two' })],
      },
    });
    expect(result.current.state.baseVersion).toBe(4);
    expect(result.current.state.phase).toBe('saving');
    expect(result.current.state.dirty).toBe(true);
    expect(result.current.state.draft.annotations.items.map((item) => item.id)).toEqual([
      'one',
      'two',
    ]);

    await advance(800);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    await act(async () => {
      second.resolve(
        ok({ canvas_version: 5, updated_at: '2026-01-03T00:00:00.000Z' }),
      );
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(result.current.state.phase).toBe('saved');
    expect(result.current.state.baseVersion).toBe(5);
    expect(result.current.state.dirty).toBe(false);
    await advance(5000);
    expect(fetchMock).toHaveBeenCalledTimes(2);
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

  it('flushes a pending debounce immediately and sends one PUT when unmounted', async () => {
    vi.useFakeTimers();
    installFetch(() => ok({ canvas_version: 4, updated_at: '2026-01-02T00:00:00.000Z' }));
    const initial = clone(baseCanvas);
    const { result, unmount } = renderHook(() => useCanvasEditor('a1', initial), { wrapper });
    await act(async () => {
      result.current.setAnnotations([annotation('local')]);
    });
    expect(requests).toHaveLength(0);
    unmount();
    expect(requests).toHaveLength(1);
    expect(requests[0].method).toBe('PUT');
    expect(requests[0].pathname).toBe('/read/articles/a1/canvas');
    expect(requests[0].body).toMatchObject({
      base_version: 3,
      annotations: { items: [expect.objectContaining({ id: 'local' })] },
    });
    await advance(5000);
    expect(requests).toHaveLength(1);
  });

  it('sends only the latest revision as one trailing PUT after an in-flight edit', async () => {
    vi.useFakeTimers();
    const first = deferred<Response>();
    const second = deferred<Response>();
    let calls = 0;
    const fetchMock = installFetch(() => {
      calls += 1;
      return calls === 1 ? first.promise : second.promise;
    });
    const initial = clone(baseCanvas);
    const { result } = renderHook(() => useCanvasEditor('a1', initial), { wrapper });

    await act(async () => {
      result.current.setAnnotations([annotation('one')]);
    });
    await advance(800);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await act(async () => {
      result.current.setAnnotations([annotation('one'), annotation('two')]);
    });
    await advance(800);
    await act(async () => {
      result.current.setAnnotations([
        annotation('one'),
        annotation('two'),
        annotation('three'),
      ]);
    });
    await advance(800);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await act(async () => {
      first.resolve(ok({ canvas_version: 4, updated_at: '2026-01-02T00:00:00.000Z' }));
      await Promise.resolve();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(requests[1].body).toMatchObject({ base_version: 4 });
    expect(
      (requests[1].body as { annotations: { items: { id: string }[] } }).annotations.items.map(
        (item) => item.id,
      ),
    ).toEqual(['one', 'two', 'three']);
    expect(result.current.state.phase).toBe('saving');

    await act(async () => {
      second.resolve(ok({ canvas_version: 5, updated_at: '2026-01-03T00:00:00.000Z' }));
      await Promise.resolve();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(result.current.state.phase).toBe('saved');
    expect(result.current.state.baseVersion).toBe(5);
    expect(result.current.state.dirty).toBe(false);
    await advance(10000);
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it('waits for an in-flight PUT on unmount and then sends the trailing latest revision', async () => {
    vi.useFakeTimers();
    const first = deferred<Response>();
    const second = deferred<Response>();
    let calls = 0;
    installFetch(() => {
      calls += 1;
      return calls === 1 ? first.promise : second.promise;
    });
    const initial = clone(baseCanvas);
    const { result, unmount } = renderHook(() => useCanvasEditor('a1', initial), { wrapper });

    await act(async () => {
      result.current.setAnnotations([annotation('one')]);
    });
    await advance(800);
    expect(requests).toHaveLength(1);
    await act(async () => {
      result.current.setAnnotations([annotation('one'), annotation('two')]);
    });

    unmount();
    expect(requests).toHaveLength(1);
    await act(async () => {
      first.resolve(ok({ canvas_version: 4, updated_at: '2026-01-02T00:00:00.000Z' }));
      await Promise.resolve();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(requests).toHaveLength(2);
    expect(requests[1].body).toMatchObject({ base_version: 4 });
    expect(
      (requests[1].body as { annotations: { items: { id: string }[] } }).annotations.items.map(
        (item) => item.id,
      ),
    ).toEqual(['one', 'two']);
    await act(async () => {
      second.resolve(ok({ canvas_version: 5, updated_at: '2026-01-03T00:00:00.000Z' }));
      await Promise.resolve();
      await Promise.resolve();
    });
    await advance(10000);
    expect(requests).toHaveLength(2);
  });

  it('stops after a failed PUT of a newer in-flight revision and only retries on demand', async () => {
    vi.useFakeTimers();
    const first = deferred<Response>();
    let calls = 0;
    installFetch(() => {
      calls += 1;
      if (calls === 1) return first.promise;
      return ok({ canvas_version: 4, updated_at: '2026-01-02T00:00:00.000Z' });
    });
    const initial = clone(baseCanvas);
    const { result } = renderHook(() => useCanvasEditor('a1', initial), { wrapper });

    await act(async () => {
      result.current.setAnnotations([annotation('one')]);
    });
    await advance(800);
    expect(requests).toHaveLength(1);
    await act(async () => {
      result.current.setAnnotations([annotation('one'), annotation('two')]);
    });
    await advance(1000);
    expect(requests).toHaveLength(1);

    await act(async () => {
      first.resolve(
        makeResponse(undefined, { status: 503, code: 50301, message: '阅读服务暂时不可用。' }),
      );
      await Promise.resolve();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(result.current.state.phase).toBe('error');
    expect(result.current.state.error).toContain('阅读服务暂时不可用');
    expect(result.current.state.draft.annotations.items.map((item) => item.id)).toEqual([
      'one',
      'two',
    ]);
    // No automatic retry storm after the error.
    await advance(10000);
    expect(requests).toHaveLength(1);

    await act(async () => {
      result.current.retrySave();
    });
    await advance(0);
    expect(requests).toHaveLength(2);
    expect(requests[1].body).toMatchObject({ base_version: 3 });
    expect(
      (requests[1].body as { annotations: { items: { id: string }[] } }).annotations.items.map(
        (item) => item.id,
      ),
    ).toEqual(['one', 'two']);
    expect(result.current.state.phase).toBe('saved');
    expect(result.current.state.baseVersion).toBe(4);
  });

  it('stops after a conflict on an in-flight newer revision without a trailing PUT', async () => {
    vi.useFakeTimers();
    const first = deferred<Response>();
    let calls = 0;
    installFetch(() => {
      calls += 1;
      if (calls === 1) return first.promise;
      return ok({ canvas_version: 10, updated_at: '2026-01-03T00:00:00.000Z' });
    });
    const server: CanvasPayload = {
      ...clone(baseCanvas),
      canvas_version: 9,
      updated_at: '2026-01-02T00:00:00.000Z',
    };
    const initial = clone(baseCanvas);
    const { result } = renderHook(() => useCanvasEditor('a1', initial), { wrapper });

    await act(async () => {
      result.current.setAnnotations([annotation('one')]);
    });
    await advance(800);
    await act(async () => {
      result.current.setAnnotations([annotation('one'), annotation('two')]);
    });

    await act(async () => {
      first.resolve(
        makeResponse(server, { status: 409, code: 40901, message: '画布版本冲突' }),
      );
      await Promise.resolve();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(result.current.state.phase).toBe('conflict');
    expect(result.current.state.draft.annotations.items.map((item) => item.id)).toEqual([
      'one',
      'two',
    ]);
    await advance(10000);
    expect(requests).toHaveLength(1);

    await act(async () => {
      result.current.overwriteWithLocal();
    });
    await advance(0);
    expect(requests).toHaveLength(2);
    expect(requests[1].body).toMatchObject({
      base_version: 9,
      annotations: {
        items: [expect.objectContaining({ id: 'one' }), expect.objectContaining({ id: 'two' })],
      },
    });
    expect(result.current.state.phase).toBe('saved');
    expect(result.current.state.baseVersion).toBe(10);
  });

  it('saveNow sends immediately without waiting for the debounce and never sends twice', async () => {
    vi.useFakeTimers();
    const response = deferred<Response>();
    const fetchMock = installFetch(() => response.promise);
    const initial = clone(baseCanvas);
    const { result } = renderHook(() => useCanvasEditor('a1', initial), { wrapper });

    await act(async () => {
      result.current.setAnnotations([annotation('local')]);
    });
    act(() => {
      void result.current.saveNow();
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(requests[0].body).toMatchObject({
      base_version: 3,
      annotations: { items: [expect.objectContaining({ id: 'local' })] },
    });
    // A second explicit save while the first is still in flight is a no-op.
    act(() => {
      void result.current.saveNow();
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await act(async () => {
      response.resolve(ok({ canvas_version: 4, updated_at: '2026-01-02T00:00:00.000Z' }));
      await Promise.resolve();
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(result.current.state.phase).toBe('saved');
    expect(result.current.state.baseVersion).toBe(4);
    await advance(5000);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('warns on beforeunload only while there are unsaved changes', async () => {
    vi.useFakeTimers();
    installFetch(() => ok({ canvas_version: 4, updated_at: '2026-01-02T00:00:00.000Z' }));
    const initial = clone(baseCanvas);
    const { result } = renderHook(() => useCanvasEditor('a1', initial), { wrapper });

    const cleanEvent = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(cleanEvent);
    expect(cleanEvent.defaultPrevented).toBe(false);

    await act(async () => {
      result.current.setAnnotations([annotation('local')]);
    });
    const dirtyEvent = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(dirtyEvent);
    expect(dirtyEvent.defaultPrevented).toBe(true);

    await advance(800);
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(result.current.state.phase).toBe('saved');
    const savedEvent = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(savedEvent);
    expect(savedEvent.defaultPrevented).toBe(false);
  });
});
