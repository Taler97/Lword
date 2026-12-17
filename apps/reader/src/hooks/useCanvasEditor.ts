import { useCallback, useEffect, useReducer, useRef } from 'react';
import { ApiError, isAbortError } from '../api';
import {
  buildCanvasPutBody,
  canvasEditorReducer,
  createCanvasEditorState,
  isCanvasPayloadData,
} from '../domain/canvasModel';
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
  const [state, dispatch] = useReducer(
    canvasEditorReducer,
    initialCanvas,
    createCanvasEditorState,
  );
  const latest = useRef(state);
  const inFlight = useRef(false);

  useEffect(() => {
    latest.current = state;
  }, [state]);

  const save = useCallback(async () => {
    const snapshot = latest.current;
    if (snapshot.phase !== 'dirty' || !snapshot.dirty || inFlight.current) return;

    inFlight.current = true;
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
      } else {
        dispatch({ type: 'save-success', revision: requestRevision, result });
      }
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
              dispatch({ type: 'save-error', message: '画布发生冲突，但无法读取服务端版本。' });
            }
          } catch (refreshError) {
            dispatch({ type: 'save-error', message: messageOf(refreshError) });
          }
        }
      } else {
        dispatch({ type: 'save-error', message: messageOf(error) });
      }
    } finally {
      inFlight.current = false;
    }
  }, [api, articleUid]);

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

  const setAnnotations = useCallback((items: CanvasAnnotation[]) => {
    const annotations: CanvasAnnotationSet = { version: 1, items };
    dispatch({ type: 'update-annotations', annotations });
  }, []);

  const addAnnotations = useCallback((items: CanvasAnnotation[]) => {
    if (items.length === 0) return;
    const current = latest.current.draft.annotations.items;
    dispatch({
      type: 'update-annotations',
      annotations: { version: 1, items: [...current, ...items] },
    });
  }, []);

  const removeAnnotations = useCallback((ids: readonly string[]) => {
    if (ids.length === 0) return;
    const remove = new Set(ids);
    const current = latest.current.draft.annotations.items;
    dispatch({
      type: 'update-annotations',
      annotations: { version: 1, items: current.filter((item) => !remove.has(item.id)) },
    });
  }, []);

  const setViewState = useCallback((viewState: CanvasViewState, history = true) => {
    dispatch({ type: 'update-view', view_state: viewState, history });
  }, []);

  const undo = useCallback(() => dispatch({ type: 'undo' }), []);
  const redo = useCallback(() => dispatch({ type: 'redo' }), []);
  const retrySave = useCallback(() => dispatch({ type: 'retry' }), []);
  const loadServerVersion = useCallback(() => dispatch({ type: 'resolve-load-server' }), []);
  const overwriteWithLocal = useCallback(() => dispatch({ type: 'resolve-overwrite' }), []);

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
