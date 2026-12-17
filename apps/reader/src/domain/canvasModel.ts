import type {
  CanvasAnnotation,
  CanvasAnnotationSet,
  CanvasPayload,
  CanvasPutResult,
  CanvasViewState,
} from '../types';
import type { GrammarAnchor } from '../types';
import { readGrammarText } from './anchor';
import type { NormalizedSelection } from './anchor';

export interface CanvasSnapshot {
  annotations: CanvasAnnotationSet;
  view_state: CanvasViewState;
}

export type CanvasPhase = 'idle' | 'dirty' | 'saving' | 'saved' | 'error' | 'conflict';

export interface CanvasEditorState {
  draft: CanvasPayload;
  baseVersion: number;
  baseUpdatedAt: string | null;
  dirty: boolean;
  phase: CanvasPhase;
  error: string | null;
  conflict: CanvasPayload | null;
  revision: number;
  urgent: boolean;
  undoStack: CanvasSnapshot[];
  redoStack: CanvasSnapshot[];
  /** True after the user explicitly chose local-over-server; cleared on success. */
  clearHistoryOnSuccess: boolean;
}

export type CanvasEditorAction =
  | { type: 'update-annotations'; annotations: CanvasAnnotationSet }
  | { type: 'update-view'; view_state: CanvasViewState; history?: boolean }
  | { type: 'send' }
  | { type: 'save-success'; revision: number; result: CanvasPutResult }
  | { type: 'save-conflict'; server: CanvasPayload }
  | { type: 'save-error'; message: string }
  | { type: 'retry' }
  | { type: 'undo' }
  | { type: 'redo' }
  | { type: 'resolve-load-server'; server?: CanvasPayload }
  | { type: 'resolve-overwrite' };

const HISTORY_LIMIT = 50;

export function emptyCanvasPayload(): CanvasPayload {
  return {
    canvas_version: 0,
    annotations: { version: 1, items: [] },
    view_state: {},
    updated_at: null,
  };
}

function asRecord(value: unknown): Record<string, unknown> {
  return value !== null && typeof value === 'object' ? (value as Record<string, unknown>) : {};
}

export function normalizeCanvasPayload(value: unknown): CanvasPayload {
  const raw = asRecord(value);
  const annotationsRaw = asRecord(raw.annotations);
  const items = Array.isArray(annotationsRaw.items)
    ? (annotationsRaw.items.filter(
        (item): item is CanvasAnnotation =>
          item !== null && typeof item === 'object' && typeof (item as { id?: unknown }).id === 'string',
      ) as CanvasAnnotation[])
    : [];
  return {
    canvas_version:
      typeof raw.canvas_version === 'number' && Number.isFinite(raw.canvas_version)
        ? raw.canvas_version
        : 0,
    annotations: { version: 1, items },
    view_state: asRecord(raw.view_state) as CanvasViewState,
    updated_at: typeof raw.updated_at === 'string' ? raw.updated_at : null,
  };
}

/** Validation for a 409 body (it is the full latest CanvasPayload). */
export function isCanvasPayloadData(value: unknown): value is CanvasPayload {
  const raw = asRecord(value);
  const annotations = asRecord(raw.annotations);
  return (
    typeof raw.canvas_version === 'number' &&
    Number.isFinite(raw.canvas_version) &&
    annotations !== null &&
    Array.isArray(annotations.items)
  );
}

export function createCanvasEditorState(initial: CanvasPayload): CanvasEditorState {
  const payload = normalizeCanvasPayload(initial);
  return {
    draft: payload,
    baseVersion: payload.canvas_version,
    baseUpdatedAt: payload.updated_at,
    dirty: false,
    phase: 'idle',
    error: null,
    conflict: null,
    revision: 0,
    urgent: false,
    undoStack: [],
    redoStack: [],
    clearHistoryOnSuccess: false,
  };
}

export function snapshotOf(draft: CanvasPayload): CanvasSnapshot {
  return { annotations: draft.annotations, view_state: draft.view_state };
}

function withLocalChange(
  state: CanvasEditorState,
  change: Partial<CanvasSnapshot>,
  history: boolean,
): CanvasEditorState {
  const undoStack = history
    ? [...state.undoStack, snapshotOf(state.draft)].slice(-HISTORY_LIMIT)
    : state.undoStack;
  const redoStack = history ? [] : state.redoStack;
  const phase =
    state.phase === 'conflict' || state.phase === 'saving' ? state.phase : 'dirty';
  return {
    ...state,
    draft: { ...state.draft, ...change },
    dirty: true,
    phase,
    error: null,
    urgent: false,
    revision: state.revision + 1,
    undoStack,
    redoStack,
  };
}

function restoreSnapshot(
  state: CanvasEditorState,
  next: CanvasSnapshot,
  undoStack: CanvasSnapshot[],
  redoStack: CanvasSnapshot[],
): CanvasEditorState {
  const phase =
    state.phase === 'conflict' || state.phase === 'saving' ? state.phase : 'dirty';
  return {
    ...state,
    draft: { ...state.draft, annotations: next.annotations, view_state: next.view_state },
    dirty: true,
    phase,
    error: null,
    urgent: false,
    revision: state.revision + 1,
    undoStack,
    redoStack,
  };
}

export function canvasEditorReducer(
  state: CanvasEditorState,
  action: CanvasEditorAction,
): CanvasEditorState {
  switch (action.type) {
    case 'update-annotations':
      return withLocalChange(state, { annotations: action.annotations }, true);
    case 'update-view':
      return withLocalChange(state, { view_state: action.view_state }, action.history !== false);
    case 'undo': {
      if (state.undoStack.length === 0) return state;
      const previous = state.undoStack[state.undoStack.length - 1];
      const redoStack = [...state.redoStack, snapshotOf(state.draft)].slice(-HISTORY_LIMIT);
      return restoreSnapshot(state, previous, state.undoStack.slice(0, -1), redoStack);
    }
    case 'redo': {
      if (state.redoStack.length === 0) return state;
      const next = state.redoStack[state.redoStack.length - 1];
      const undoStack = [...state.undoStack, snapshotOf(state.draft)].slice(-HISTORY_LIMIT);
      return restoreSnapshot(state, next, undoStack, state.redoStack.slice(0, -1));
    }
    case 'send':
      if (!state.dirty || state.phase !== 'dirty' || state.conflict) return state;
      return { ...state, phase: 'saving', urgent: false, error: null };
    case 'save-success': {
      if (state.phase !== 'saving') return state;
      const latest = state.revision === action.revision;
      const clearHistory = state.clearHistoryOnSuccess;
      return {
        ...state,
        draft: {
          ...state.draft,
          canvas_version: action.result.canvas_version,
          updated_at: action.result.updated_at,
        },
        baseVersion: action.result.canvas_version,
        baseUpdatedAt: action.result.updated_at,
        dirty: !latest,
        phase: latest ? 'saved' : 'dirty',
        error: null,
        urgent: false,
        clearHistoryOnSuccess: false,
        undoStack: clearHistory ? [] : state.undoStack,
        redoStack: clearHistory ? [] : state.redoStack,
      };
    }
    case 'save-conflict':
      if (state.phase !== 'saving') return state;
      return {
        ...state,
        phase: 'conflict',
        dirty: true,
        conflict: normalizeCanvasPayload(action.server),
        error: null,
        urgent: false,
      };
    case 'save-error':
      if (state.phase !== 'saving') return state;
      return {
        ...state,
        phase: 'error',
        dirty: true,
        conflict: null,
        error: action.message,
        urgent: false,
      };
    case 'retry':
      if (!state.dirty || state.phase === 'conflict' || state.phase === 'saving') return state;
      return { ...state, phase: 'dirty', error: null, urgent: true };
    case 'resolve-load-server': {
      const server = action.server ?? state.conflict;
      if (!server) return state;
      const payload = normalizeCanvasPayload(server);
      return {
        ...state,
        draft: payload,
        baseVersion: payload.canvas_version,
        baseUpdatedAt: payload.updated_at,
        dirty: false,
        phase: 'idle',
        error: null,
        conflict: null,
        urgent: false,
        revision: state.revision + 1,
        undoStack: [],
        redoStack: [],
        clearHistoryOnSuccess: false,
      };
    }
    case 'resolve-overwrite': {
      if (!state.conflict) return state;
      const server = state.conflict;
      return {
        ...state,
        draft: {
          ...state.draft,
          // The overwrite PUT uses the conflict's canvas_version as base_version.
          canvas_version: server.canvas_version,
          updated_at: server.updated_at,
        },
        baseVersion: server.canvas_version,
        baseUpdatedAt: server.updated_at,
        phase: 'dirty',
        dirty: true,
        error: null,
        conflict: null,
        urgent: true,
        clearHistoryOnSuccess: true,
      };
    }
    default:
      return state;
  }
}

export function buildCanvasPutBody(state: CanvasEditorState): {
  base_version: number;
  annotations: CanvasAnnotationSet;
  view_state: CanvasViewState;
} {
  return {
    base_version: state.baseVersion,
    annotations: state.draft.annotations,
    view_state: state.draft.view_state,
  };
}

let idCounter = 0;

export function newCanvasAnnotationId(): string {
  const cryptoApi = globalThis.crypto as Crypto | undefined;
  if (cryptoApi && typeof cryptoApi.randomUUID === 'function') {
    return `c_${cryptoApi.randomUUID()}`;
  }
  idCounter += 1;
  return `c_${Date.now().toString(36)}_${idCounter}_${Math.random().toString(36).slice(2, 10)}`;
}

export function highlightAnnotationsForSelection(
  body: Parameters<typeof readGrammarText>[0],
  selection: NormalizedSelection,
  color: CanvasAnnotation['color'],
  idFactory: () => string = newCanvasAnnotationId,
): CanvasAnnotation[] {
  if (selection.kind !== 'sentence' && selection.kind !== 'paragraph') return [];
  const drawn = readGrammarText(body, selection.anchor);
  if (!drawn) return [];
  const annotations: CanvasAnnotation[] = [];
  for (const segment of drawn.segments) {
    if (!segment.text) continue;
    annotations.push({
      id: idFactory(),
      type: 'highlight',
      color,
      range: {
        para_idx: segment.para_idx,
        sentence_idx: segment.sentence_idx,
        char_start: segment.offset_start,
        char_end: segment.offset_end,
      },
    });
  }
  return annotations;
}

export function anchorEquals(a: GrammarAnchor, b: GrammarAnchor): boolean {
  return (
    a.start.para_idx === b.start.para_idx &&
    a.start.sentence_idx === b.start.sentence_idx &&
    a.start.offset === b.start.offset &&
    a.end.para_idx === b.end.para_idx &&
    a.end.sentence_idx === b.end.sentence_idx &&
    a.end.offset === b.end.offset
  );
}
