import { describe, expect, it } from 'vitest';
import {
  buildCanvasPutBody,
  canvasEditorReducer,
  createCanvasEditorState,
  highlightAnnotationsForSelection,
  isCanvasPayloadData,
  normalizeCanvasPayload,
} from './canvasModel';
import type { CanvasAnnotation, CanvasPayload } from '../types';
import { baseCanvas, clone, firstParagraphAnchor, testBody } from '../test/fixtures';

function annotation(id: string, text = 'Alpha'): CanvasAnnotation {
  return {
    id,
    type: 'highlight',
    color: 'yellow',
    range: { para_idx: 0, sentence_idx: 0, char_start: 0, char_end: text.length },
  };
}

function annotations(items: CanvasAnnotation[]) {
  return { version: 1 as const, items };
}

function dirtyAtVersion3() {
  const initial = createCanvasEditorState(baseCanvas);
  const dirty = canvasEditorReducer(initial, {
    type: 'update-annotations',
    annotations: annotations([annotation('local-1')]),
  });
  return canvasEditorReducer(dirty, { type: 'send' });
}

describe('normalizeCanvasPayload / isCanvasPayloadData', () => {
  it('keeps valid payload fields, unknown view_state keys and item ids', () => {
    const payload = normalizeCanvasPayload({
      ...baseCanvas,
      annotations: {
        version: 1,
        items: [annotation('a'), { noId: true }, null],
      },
      view_state: { scale: 1.25, offset_x: 12, custom: 'keep-me' },
    });
    expect(payload.canvas_version).toBe(3);
    expect(payload.annotations.items.map((item) => item.id)).toEqual(['a']);
    expect(payload.view_state.custom).toBe('keep-me');
  });

  it('falls back safely for absent fields and rejects malformed conflict data', () => {
    expect(normalizeCanvasPayload(null)).toEqual({
      canvas_version: 0,
      annotations: { version: 1, items: [] },
      view_state: {},
      updated_at: null,
    });
    expect(isCanvasPayloadData(baseCanvas)).toBe(true);
    expect(isCanvasPayloadData({ canvas_version: 2 })).toBe(false);
    expect(isCanvasPayloadData({ canvas_version: 2, annotations: {} })).toBe(false);
    expect(isCanvasPayloadData(null)).toBe(false);
  });
});

describe('undo/redo snapshots', () => {
  it('undo restores annotations and view_state, redo reapplies them', () => {
    let state = createCanvasEditorState(baseCanvas);
    state = canvasEditorReducer(state, {
      type: 'update-annotations',
      annotations: annotations([annotation('one')]),
    });
    state = canvasEditorReducer(state, {
      type: 'update-view',
      view_state: { scale: 1.5, offset_x: 20, offset_y: 10 },
    });
    expect(state.undoStack).toHaveLength(2);
    expect(state.revision).toBe(2);

    state = canvasEditorReducer(state, { type: 'undo' });
    expect(state.draft.annotations.items).toHaveLength(1);
    expect(state.draft.view_state).toEqual({ scale: 1, offset_x: 0, offset_y: 0 });
    expect(state.redoStack).toHaveLength(1);
    expect(state.revision).toBe(3);

    state = canvasEditorReducer(state, { type: 'undo' });
    expect(state.draft.annotations.items).toEqual([]);
    expect(state.redoStack).toHaveLength(2);
    expect(canvasEditorReducer(state, { type: 'undo' })).toBe(state);

    state = canvasEditorReducer(state, { type: 'redo' });
    state = canvasEditorReducer(state, { type: 'redo' });
    expect(state.draft.annotations.items.map((item) => item.id)).toEqual(['one']);
    expect(state.draft.view_state.scale).toBe(1.5);
    expect(state.redoStack).toHaveLength(0);
  });

  it('a new edit after undo clears redo, and history:false does not snapshot', () => {
    let state = createCanvasEditorState(baseCanvas);
    state = canvasEditorReducer(state, {
      type: 'update-annotations',
      annotations: annotations([annotation('one')]),
    });
    state = canvasEditorReducer(state, { type: 'undo' });
    state = canvasEditorReducer(state, {
      type: 'update-annotations',
      annotations: annotations([annotation('two')]),
    });
    expect(state.redoStack).toEqual([]);
    const undoLength = state.undoStack.length;
    state = canvasEditorReducer(state, {
      type: 'update-view',
      view_state: { scale: 1.25 },
      history: false,
    });
    expect(state.undoStack).toHaveLength(undoLength);
    // Undo still restores the snapshot from before the pan/zoom.
    state = canvasEditorReducer(state, { type: 'undo' });
    expect(state.draft.view_state).toEqual({ scale: 1, offset_x: 0, offset_y: 0 });
  });
});

describe('canvas save state machine', () => {
  it('only sends from a dirty, conflict-free draft and goes through saving', () => {
    const idle = createCanvasEditorState(baseCanvas);
    expect(canvasEditorReducer(idle, { type: 'send' })).toBe(idle);

    const dirty = canvasEditorReducer(idle, {
      type: 'update-annotations',
      annotations: annotations([annotation('one')]),
    });
    expect(dirty.phase).toBe('dirty');
    const saving = canvasEditorReducer(dirty, { type: 'send' });
    expect(saving.phase).toBe('saving');
    expect(canvasEditorReducer(saving, { type: 'send' })).toBe(saving);
    expect(buildCanvasPutBody(saving)).toEqual({
      base_version: 3,
      annotations: annotations([annotation('one')]),
      view_state: { scale: 1, offset_x: 0, offset_y: 0 },
    });
  });

  it('keeps edits made while a PUT is in flight dirty after that older PUT succeeds', () => {
    const savingRev1 = dirtyAtVersion3();
    const editedDuringSave = canvasEditorReducer(savingRev1, {
      type: 'update-annotations',
      annotations: annotations([annotation('one'), annotation('two')]),
    });
    expect(editedDuringSave.revision).toBe(2);
    expect(editedDuringSave.phase).toBe('saving');

    const result = canvasEditorReducer(editedDuringSave, {
      type: 'save-success',
      revision: 1,
      result: {
        canvas_version: 4,
        updated_at: '2026-01-02T00:00:00.000Z',
      },
    });
    expect(result.baseVersion).toBe(4);
    expect(result.draft.canvas_version).toBe(4);
    expect(result.draft.annotations.items).toHaveLength(2);
    expect(result.dirty).toBe(true);
    expect(result.phase).toBe('dirty');
  });

  it('turns a 409 into paused conflict while preserving the local draft and history', () => {
    const saving = dirtyAtVersion3();
    const server: CanvasPayload = {
      ...clone(baseCanvas),
      canvas_version: 9,
      updated_at: '2026-01-02T00:00:00.000Z',
      annotations: annotations([annotation('from-server')]),
      view_state: { scale: 1.5, offset_x: 30, offset_y: 0 },
    };
    const conflict = canvasEditorReducer(saving, { type: 'save-conflict', server });

    expect(conflict.phase).toBe('conflict');
    expect(conflict.dirty).toBe(true);
    expect(conflict.conflict?.canvas_version).toBe(9);
    expect(conflict.draft.annotations.items.map((item) => item.id)).toEqual(['local-1']);
    expect(conflict.baseVersion).toBe(3);
    expect(conflict.undoStack).toHaveLength(1);

    // Editing, undo/redo and send all stay paused and never start another PUT
    // base on the stale version while the conflict is unresolved.
    const edited = canvasEditorReducer(conflict, {
      type: 'update-annotations',
      annotations: annotations([annotation('local-2')]),
    });
    expect(edited.phase).toBe('conflict');
    expect(edited.draft.annotations.items.map((item) => item.id)).toEqual(['local-2']);
    expect(canvasEditorReducer(edited, { type: 'send' })).toBe(edited);
    expect(canvasEditorReducer(edited, { type: 'retry' })).toBe(edited);
    expect(edited.undoStack).toHaveLength(2);
  });

  it('load-server discards local edits, adopts the server payload and clears history', () => {
    const server: CanvasPayload = {
      ...clone(baseCanvas),
      canvas_version: 9,
      annotations: { version: 1, items: [] },
      view_state: { scale: 1.5 },
    };
    const conflict = canvasEditorReducer(dirtyAtVersion3(), {
      type: 'save-conflict',
      server,
    });
    const resolved = canvasEditorReducer(conflict, { type: 'resolve-load-server' });
    expect(resolved.draft).toEqual(server);
    expect(resolved.baseVersion).toBe(9);
    expect(resolved.dirty).toBe(false);
    expect(resolved.phase).toBe('idle');
    expect(resolved.conflict).toBeNull();
    expect(resolved.undoStack).toEqual([]);
    expect(resolved.redoStack).toEqual([]);
    expect(resolved.revision).toBe(conflict.revision + 1);
  });

  it('local overwrite targets the conflict canvas_version and clears history only after success', () => {
    const server: CanvasPayload = {
      ...clone(baseCanvas),
      canvas_version: 9,
      updated_at: '2026-01-02T00:00:00.000Z',
    };
    const conflict = canvasEditorReducer(dirtyAtVersion3(), {
      type: 'save-conflict',
      server,
    });
    const overwrite = canvasEditorReducer(conflict, { type: 'resolve-overwrite' });
    expect(overwrite.phase).toBe('dirty');
    expect(overwrite.dirty).toBe(true);
    expect(overwrite.urgent).toBe(true);
    expect(overwrite.conflict).toBeNull();
    expect(overwrite.baseVersion).toBe(9);
    expect(buildCanvasPutBody(overwrite).base_version).toBe(9);
    expect(buildCanvasPutBody(overwrite).annotations.items.map((item) => item.id)).toEqual(['local-1']);
    // The old undo history is still available while the overwrite PUT is in flight.
    expect(overwrite.undoStack).toHaveLength(1);

    const sent = canvasEditorReducer(overwrite, { type: 'send' });
    const saved = canvasEditorReducer(sent, {
      type: 'save-success',
      revision: sent.revision,
      result: { canvas_version: 10, updated_at: '2026-01-03T00:00:00.000Z' },
    });
    expect(saved.phase).toBe('saved');
    expect(saved.baseVersion).toBe(10);
    expect(saved.undoStack).toEqual([]);
    expect(saved.redoStack).toEqual([]);
    expect(saved.clearHistoryOnSuccess).toBe(false);
  });

  it('an ordinary successful save keeps undo history', () => {
    const saving = dirtyAtVersion3();
    const saved = canvasEditorReducer(saving, {
      type: 'save-success',
      revision: saving.revision,
      result: { canvas_version: 4, updated_at: '2026-01-02T00:00:00.000Z' },
    });
    expect(saved.phase).toBe('saved');
    expect(saved.undoStack).toHaveLength(1);
    expect(saved.draft.updated_at).toBe('2026-01-02T00:00:00.000Z');
  });

  it('keeps the draft on error; retry makes the next autosave urgent', () => {
    const saving = dirtyAtVersion3();
    const failed = canvasEditorReducer(saving, {
      type: 'save-error',
      message: '保存较慢，请重试。',
    });
    expect(failed.phase).toBe('error');
    expect(failed.dirty).toBe(true);
    expect(failed.error).toBe('保存较慢，请重试。');
    expect(failed.draft.annotations.items.map((item) => item.id)).toEqual(['local-1']);
    expect(failed.error).toBeTruthy();
    const retry = canvasEditorReducer(failed, { type: 'retry' });
    expect(retry.phase).toBe('dirty');
    expect(retry.urgent).toBe(true);
    expect(retry.error).toBeNull();
    expect(retry.draft.annotations.items.map((item) => item.id)).toEqual(['local-1']);
  });
});

describe('L1 annotations derived from a selection', () => {
  it('creates one highlight annotation per sentence for a whole paragraph', () => {
    const ids = ['new-1', 'new-2'];
    const created = highlightAnnotationsForSelection(
      testBody,
      { kind: 'paragraph', anchor: firstParagraphAnchor, text: '', wasWhole: true },
      'green',
      () => ids.shift()!,
    );
    expect(created).toEqual([
      {
        id: 'new-1',
        type: 'highlight',
        color: 'green',
        range: { para_idx: 0, sentence_idx: 0, char_start: 0, char_end: 21 },
      },
      {
        id: 'new-2',
        type: 'highlight',
        color: 'green',
        range: { para_idx: 0, sentence_idx: 1, char_start: 0, char_end: 17 },
      },
    ]);
  });

  it('uses unique ids by default and ignores empty or cross-paragraph selections', () => {
    const first = highlightAnnotationsForSelection(
      testBody,
      { kind: 'paragraph', anchor: firstParagraphAnchor, text: '', wasWhole: true },
      'blue',
    );
    expect(first).toHaveLength(2);
    expect(new Set(first.map((item) => item.id)).size).toBe(2);
    expect(
      highlightAnnotationsForSelection(testBody, { kind: 'empty' }, 'blue'),
    ).toEqual([]);
    expect(
      highlightAnnotationsForSelection(
        testBody,
        { kind: 'cross-paragraph', message: '跨段' },
        'blue',
      ),
    ).toEqual([]);
  });
});
