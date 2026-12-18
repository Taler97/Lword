import { useCallback, useEffect, useReducer, useRef } from 'react';
import { ApiError, isAbortError } from '../api';
import {
  buildCanvasPutBody,
  canvasEditorReducer,
  createCanvasEditorState,
  isCanvasPayloadData,
} from '../domain/canvasModel';
import type { CanvasEditorAction } from '../domain/canvasModel';
import type {
  CanvasAnnotation,
  CanvasAnnotationSet,
  CanvasPayload,
  CanvasPutResult,
  CanvasViewState,
} from '../types';
import { useApi } from './useApi';

const AUTOSAVE_DELAY_MS = 800;

function conflictFrom(error: ApiError): CanvasPayload | null {
  return error.status === 409 && isCanvasPayloadData(error.data) ? error.data : null;
}

function messageOf(error: unknown): string {
  return error instanceof Error && error.message
    ? error.message
    : '画布保存失败，请稍后重试。';
}

/**
 * L1 editor transport. It knows nothing about grammar: every request here is
 * a canvas GET/PUT, and L2 never changes its reducer state or canvas_version.
 *
 * The component mounts once the initial canvas GET has succeeded. Server
 * payloads are therefore immutable inputs to the initial reducer state.
 */
export function useCanvasEditor(articleUid: string, initialCanvas: CanvasPayload) {
  const api = useApi();
  const [state, rawDispatch] = useReducer(
    canvasEditorReducer,
    initialCanvas,
    createCanvasEditorState,
  );
  // Mirrors the reducer synchronously so autosave can inspect the newest
  // revision immediately after an awaited PUT resolves (before React commits).
  // After unmount this ref keeps advancing, but no React update is scheduled.
  const latest = useRef(state);
  const mounted = useRef(true);
  const inFlight = useRef(false);

  const dispatch = useCallback((action: CanvasEditorAction) => {
    const next = canvasEditorReducer(latest.current, action);
    if (next === latest.current) return;
    latest.current = next;
    if (mounted.current) rawDispatch(action);
  }, []);

  const save = useCallback(async () => {
    if (inFlight.current) return;
    if (latest.current.phase !== 'dirty' || !latest.current.dirty) return;

    inFlight.current = true;
    try {
      // Serialize PUTs. A successful save leaves a newer revision dirty, so
      // send that revision next instead of dropping the edits made in flight.
      for (;;) {
        const snapshot = latest.current;
        if (snapshot.phase !== 'dirty' || !snapshot.dirty) break;
        const requestRevision = snapshot.revision;
        dispatch({ type: 'send' });
        try {
          const result = await api.put<CanvasPutResult>(
            `/read/articles/${encodeURIComponent(articleUid)}/canvas`,
            buildCanvasPutBody(snapshot),
          );
          if (
            !result ||
            typeof result.canvas_version !== 'number' ||
            typeof result.updated_at !== 'string'
          ) {
            dispatch({ type: 'save-error', message: '画布保存返回了无法识别的结果。' });
            break;
          }
          dispatch({ type: 'save-success', revision: requestRevision, result });
        } catch (error) {
          if (isAbortError(error)) {
            // A transport-level abort is still a failed attempt; keep the draft.
            dispatch({ type: 'save-error', message: '画布保存已中断，本地草稿仍在，请重试。' });
          } else if (error instanceof ApiError && error.status === 409) {
            const server = conflictFrom(error);
            if (server) {
              dispatch({ type: 'save-conflict', server });
            } else {
              // Some gateways strip the 409 body. Fetch the authoritative server
              // layer rather than guessing a canvas_version.
              try {
                const fresh = await api.get<CanvasPayload>(
                  `/read/articles/${encodeURIComponent(articleUid)}/canvas`,
                );
                if (isCanvasPayloadData(fresh)) {
                  dispatch({ type: 'save-conflict', server: fresh });
                } else {
                  dispatch({
                    type: 'save-error',
                    message: '画布发生冲突，但无法读取服务端版本。',
                  });
                }
              } catch (refreshError) {
                dispatch({ type: 'save-error', message: messageOf(refreshError) });
              }
            }
          } else {
            dispatch({ type: 'save-error', message: messageOf(error) });
          }
          // Only a successful save falls through to the trailing PUT; an error
          // or a conflict pauses autosave until an explicit user action.
          break;
        }
      }
    } finally {
      inFlight.current = false;
    }
  }, [api, articleUid, dispatch]);

  // Debounced, strictly one PUT in flight. A 409 or a failed PUT changes the
  // phase, which pauses this effect until an explicit retry/overwrite.
  useEffect(() => {
    if (state.phase !== 'dirty') return undefined;
    const delay = state.urgent ? 0 : AUTOSAVE_DELAY_MS;
    const timer = window.setTimeout(() => {
      void save();
    }, delay);
    return () => window.clearTimeout(timer);
  }, [state.phase, state.revision, state.urgent, state.dirty, save]);

  const saveRef = useRef(save);
  useEffect(() => {
    saveRef.current = save;
  }, [save]);

  // The debounce timer dies with the component. Flush a draft that was only
  // waiting for it; if a PUT is already in flight, its completion path reads
  // the latest ref and sends the trailing revision through the same
  // request-only path. Unmount cleanup must not dispatch React updates.
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      const snapshot = latest.current;
      if (snapshot.dirty && snapshot.phase === 'dirty' && !inFlight.current) {
        void saveRef.current();
      }
    };
  }, []);

  useEffect(() => {
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      if (!latest.current.dirty) return;
      // Best-effort prompt only. The canvas body may exceed the 64 KB
      // keepalive limit, so do not try to force the PUT to outlive the page.
      event.preventDefault();
      event.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, []);

  const setAnnotations = useCallback((items: CanvasAnnotation[]) => {
    const annotations: CanvasAnnotationSet = { version: 1, items };
    dispatch({ type: 'update-annotations', annotations });
  }, [dispatch]);

  const addAnnotations = useCallback((items: CanvasAnnotation[]) => {
    if (items.length === 0) return;
    const current = latest.current.draft.annotations.items;
    dispatch({
      type: 'update-annotations',
      annotations: { version: 1, items: [...current, ...items] },
    });
  }, [dispatch]);

  const removeAnnotations = useCallback((ids: readonly string[]) => {
    if (ids.length === 0) return;
    const remove = new Set(ids);
    const current = latest.current.draft.annotations.items;
    dispatch({
      type: 'update-annotations',
      annotations: { version: 1, items: current.filter((item) => !remove.has(item.id)) },
    });
  }, [dispatch]);

  const setViewState = useCallback((viewState: CanvasViewState, history = true) => {
    dispatch({ type: 'update-view', view_state: viewState, history });
  }, [dispatch]);

  const undo = useCallback(() => dispatch({ type: 'undo' }), [dispatch]);
  const redo = useCallback(() => dispatch({ type: 'redo' }), [dispatch]);
  const retrySave = useCallback(() => dispatch({ type: 'retry' }), [dispatch]);
  const loadServerVersion = useCallback(
    () => dispatch({ type: 'resolve-load-server' }),
    [dispatch],
  );
  const overwriteWithLocal = useCallback(
    () => dispatch({ type: 'resolve-overwrite' }),
    [dispatch],
  );

  return {
    state,
    canUndo: state.undoStack.length > 0,
    canRedo: state.redoStack.length > 0,
    setAnnotations,
    addAnnotations,
    removeAnnotations,
    setViewState,
    undo,
    redo,
    retrySave,
    saveNow: save,
    loadServerVersion,
    overwriteWithLocal,
  };
}

export type CanvasEditor = ReturnType<typeof useCanvasEditor>;
