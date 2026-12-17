import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { RefObject } from 'react';
import {
  computeOverlayGeometry,
  emptyOverlayGeometry,
  type OverlayGeometry,
} from '../domain/overlayGeometry';
import type { ArticleBody, CanvasAnnotation, GrammarItem } from '../types';

export interface OverlayGeometryInput {
  rootRef: RefObject<HTMLElement | null>;
  stageRef: RefObject<HTMLElement | null>;
  scale: number;
  body: ArticleBody;
  annotations: CanvasAnnotation[];
  grammarItems: GrammarItem[];
}

/**
 * Recomputes Range → stage-local geometry in a coalesced requestAnimationFrame.
 * Triggers: content/render changes, scale changes, ResizeObserver on the
 * article/stage, window resize, and FontFaceSet ready/loadingdone.
 */
export function useOverlayGeometry({
  rootRef,
  stageRef,
  scale,
  body,
  annotations,
  grammarItems,
}: OverlayGeometryInput): OverlayGeometry {
  const [geometry, setGeometry] = useState<OverlayGeometry>(emptyOverlayGeometry);
  const frame = useRef<number | null>(null);

  const compute = useCallback(() => {
    const root = rootRef.current;
    const stage = stageRef.current;
    if (!root || !stage) return;
    setGeometry(
      computeOverlayGeometry(root, stage, scale, body, annotations, grammarItems),
    );
  }, [rootRef, stageRef, scale, body, annotations, grammarItems]);

  const computeRef = useRef(compute);
  const schedule = useCallback(() => {
    if (frame.current !== null) return;
    frame.current = window.requestAnimationFrame(() => {
      frame.current = null;
      computeRef.current();
    });
  }, []);

  useLayoutEffect(() => {
    computeRef.current = compute;
    schedule();
  }, [compute, schedule]);

  useEffect(() => {
    const root = rootRef.current;
    const stage = stageRef.current;
    if (!root || !stage) return undefined;

    schedule();
    const observer = new ResizeObserver(schedule);
    observer.observe(root);
    observer.observe(stage);
    window.addEventListener('resize', schedule);

    const fonts = (
      document as Document & {
        fonts?: {
          ready?: Promise<unknown>;
          addEventListener?: (type: string, listener: () => void) => void;
          removeEventListener?: (type: string, listener: () => void) => void;
        };
      }
    ).fonts;
    let cancelled = false;
    const onFonts = () => {
      if (!cancelled) schedule();
    };
    fonts?.addEventListener?.('loadingdone', onFonts);
    fonts?.ready?.then(onFonts).catch(() => undefined);

    return () => {
      cancelled = true;
      observer.disconnect();
      window.removeEventListener('resize', schedule);
      fonts?.removeEventListener?.('loadingdone', onFonts);
      if (frame.current !== null) {
        window.cancelAnimationFrame(frame.current);
        frame.current = null;
      }
    };
  }, [rootRef, stageRef, schedule]);

  return geometry;
}
