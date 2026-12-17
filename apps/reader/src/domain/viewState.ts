import type { CanvasViewState } from '../types';

export const MIN_SCALE = 0.75;
export const MAX_SCALE = 1.75;
export const DEFAULT_SCALE = 1;

function finiteNumber(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value);
}

export function clampScale(scale: number): number {
  return Math.min(MAX_SCALE, Math.max(MIN_SCALE, Math.round(scale * 100) / 100));
}

export function readScale(view: CanvasViewState): number {
  return finiteNumber(view.scale) ? clampScale(view.scale) : DEFAULT_SCALE;
}

export interface ViewOffset {
  x: number;
  y: number;
}

export function readOffset(view: CanvasViewState): ViewOffset {
  return {
    x: finiteNumber(view.offset_x) ? Math.max(0, view.offset_x) : 0,
    y: finiteNumber(view.offset_y) ? Math.max(0, view.offset_y) : 0,
  };
}

/** Preserve unknown view_state fields while changing the reader's own zoom. */
export function withScale(view: CanvasViewState, scale: number): CanvasViewState {
  return { ...view, scale: clampScale(scale) };
}

/** Preserve unknown view_state fields while nudging the reader's own pan. */
export function withOffset(view: CanvasViewState, offset: ViewOffset): CanvasViewState {
  return { ...view, offset_x: Math.max(0, offset.x), offset_y: Math.max(0, offset.y) };
}
