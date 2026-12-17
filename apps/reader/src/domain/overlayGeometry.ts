import { mapLabelToArticleRanges, type ArticleRange } from './anchor';
import type {
  ArticleBody,
  CanvasAnnotation,
  CanvasColor,
  GrammarAnchor,
  GrammarItem,
  GrammarPoint,
} from '../types';

export interface StageRect {
  x: number;
  y: number;
  width: number;
  height: number;
}

export type CanvasShape =
  | (StageRect & {
      kind: 'rect';
      key: string;
      annotationId: string;
      color: CanvasColor;
      mode: 'highlight' | 'underline' | 'circle';
    })
  | {
      kind: 'connector';
      key: string;
      annotationId: string;
      color: CanvasColor;
      x1: number;
      y1: number;
      x2: number;
      y2: number;
    }
  | {
      kind: 'pen';
      key: string;
      annotationId: string;
      color: CanvasColor;
      points: { x: number; y: number }[];
    }
  | (StageRect & {
      kind: 'note';
      key: string;
      annotationId: string;
      color: CanvasColor;
    });

export interface GrammarShape extends StageRect {
  key: string;
  itemId: string;
  labelIndex: number;
  tag: string;
}

export interface OverlayGeometry {
  width: number;
  height: number;
  canvas: CanvasShape[];
  grammar: GrammarShape[];
}

export function emptyOverlayGeometry(): OverlayGeometry {
  return { width: 0, height: 0, canvas: [], grammar: [] };
}

interface IndexedSentence {
  body: HTMLElement;
  textNode: Text | null;
  text: string;
}

type SentenceIndex = Map<string, IndexedSentence>;

function sentenceIndexKey(paraIdx: number, sentenceIdx: number): string {
  return `${paraIdx}:${sentenceIdx}`;
}

/**
 * L0 is rendered by us, so each data-l0-body is a single text node. Building
 * an index once avoids repeated attribute selectors (and CSS.escape issues).
 */
function indexSentences(root: HTMLElement): SentenceIndex {
  const index: SentenceIndex = new Map();
  const bodies = root.querySelectorAll<HTMLElement>('[data-l0-body]');
  bodies.forEach((body) => {
    const sentenceElement = body.closest<HTMLElement>('[data-sentence]');
    const paragraphElement = body.closest<HTMLElement>('[data-para]');
    const paraIdx = Number(paragraphElement?.dataset.para);
    const sentenceIdx = Number(sentenceElement?.dataset.sentence);
    if (!Number.isInteger(paraIdx) || !Number.isInteger(sentenceIdx)) return;
    const first = body.firstChild;
    const textNode = first && first.nodeType === Node.TEXT_NODE ? (first as Text) : null;
    index.set(sentenceIndexKey(paraIdx, sentenceIdx), {
      body,
      textNode,
      text: textNode?.data ?? body.textContent ?? '',
    });
  });
  return index;
}

function articleRangeForSpan(
  index: SentenceIndex,
  span: Pick<ArticleRange, 'para_idx' | 'sentence_idx' | 'char_start' | 'char_end'>,
): Range | null {
  const start = index.get(sentenceIndexKey(span.para_idx, span.sentence_idx));
  const end = index.get(sentenceIndexKey(span.para_idx, span.sentence_idx));
  if (!start?.textNode || !end?.textNode) return null;
  const length = start.text.length;
  if (
    !Number.isInteger(span.char_start) ||
    !Number.isInteger(span.char_end) ||
    span.char_start < 0 ||
    span.char_end < span.char_start ||
    span.char_end > length
  ) {
    return null;
  }
  const doc = start.body.ownerDocument;
  const range = doc.createRange();
  range.setStart(start.textNode, span.char_start);
  range.setEnd(end.textNode, span.char_end);
  return range;
}

function round(value: number): number {
  return Math.round(value * 100) / 100;
}

function toStageRect(
  rect: Pick<DOMRect, 'left' | 'top' | 'width' | 'height'>,
  stageRect: DOMRect,
  scale: number,
): StageRect {
  return {
    x: round((rect.left - stageRect.left) / scale),
    y: round((rect.top - stageRect.top) / scale),
    width: round(rect.width / scale),
    height: round(rect.height / scale),
  };
}

function rangeClientRects(range: Range): DOMRect[] {
  return Array.from(range.getClientRects()).filter(
    (rect) => rect.width > 0 && rect.height > 0,
  );
}

function stageRectsForSpan(
  index: SentenceIndex,
  stageRect: DOMRect,
  scale: number,
  span: Pick<ArticleRange, 'para_idx' | 'sentence_idx' | 'char_start' | 'char_end'>,
): StageRect[] {
  const range = articleRangeForSpan(index, span);
  if (!range) return [];
  return rangeClientRects(range).map((rect) => toStageRect(rect, stageRect, scale));
}

function pointInStage(
  index: SentenceIndex,
  stageRect: DOMRect,
  scale: number,
  point: Pick<GrammarPoint, 'para_idx' | 'sentence_idx' | 'offset'>,
): { x: number; y: number } | null {
  const sentence = index.get(sentenceIndexKey(point.para_idx, point.sentence_idx));
  if (!sentence) return null;
  const length = sentence.text.length;
  if (!Number.isInteger(point.offset) || point.offset < 0 || point.offset > length) return null;
  if (length > 0 && sentence.textNode) {
    const from = Math.min(point.offset, length - 1);
    const doc = sentence.body.ownerDocument;
    const range = doc.createRange();
    range.setStart(sentence.textNode, from);
    range.setEnd(sentence.textNode, from + 1);
    const rect = rangeClientRects(range)[0];
    if (rect) {
      const local = toStageRect(rect, stageRect, scale);
      return {
        x: round(point.offset >= length ? local.x + local.width : local.x),
        y: round(local.y + local.height / 2),
      };
    }
  }
  const bodyRect = sentence.body.getBoundingClientRect();
  return {
    x: round((bodyRect.left - stageRect.left) / scale),
    y: round((bodyRect.top - stageRect.top) / scale + Math.max(bodyRect.height, 18) / scale / 2),
  };
}

function spanCenterOrStart(
  index: SentenceIndex,
  stageRect: DOMRect,
  scale: number,
  span: Pick<ArticleRange, 'para_idx' | 'sentence_idx' | 'char_start' | 'char_end'>,
): { x: number; y: number } | null {
  const rects = stageRectsForSpan(index, stageRect, scale, span);
  if (rects.length === 0) {
    return pointInStage(index, stageRect, scale, {
      para_idx: span.para_idx,
      sentence_idx: span.sentence_idx,
      offset: span.char_start,
    });
  }
  const first = rects[0];
  return { x: round(first.x + first.width / 2), y: round(first.y + first.height / 2) };
}

function grammarShapes(
  body: ArticleBody,
  index: SentenceIndex,
  stageRect: DOMRect,
  scale: number,
  items: GrammarItem[],
): GrammarShape[] {
  const shapes: GrammarShape[] = [];
  items.forEach((item, itemIndex) => {
    if (!item || !item.anchor || !Array.isArray(item.labels)) return;
    item.labels.forEach((label, labelIndex) => {
      if (!label || typeof label.tag !== 'string') return;
      const ranges = mapLabelToArticleRanges(body, item.anchor as GrammarAnchor, label);
      ranges.forEach((range, rangeIndex) => {
        stageRectsForSpan(index, stageRect, scale, range).forEach((rect, rectIndex) => {
          shapes.push({
            ...rect,
            key: `g:${itemIndex}:${item.item_id}:${labelIndex}:${rangeIndex}:${rectIndex}`,
            itemId: item.item_id,
            labelIndex,
            tag: label.tag,
          });
        });
      });
    });
  });
  return shapes;
}

/**
 * Convert DOM Range client rectangles into stage-local coordinates exactly
 * once per frame. Nothing in this function is persisted to the server.
 */
export function computeOverlayGeometry(
  root: HTMLElement,
  stage: HTMLElement,
  scale: number,
  body: ArticleBody,
  annotations: CanvasAnnotation[],
  grammarItems: GrammarItem[],
): OverlayGeometry {
  const stageRect = stage.getBoundingClientRect();
  const safeScale = Number.isFinite(scale) && scale > 0 ? scale : 1;
  const index = indexSentences(root);
  const canvas: CanvasShape[] = [];

  annotations.forEach((annotation, annotationIndex) => {
    if (!annotation || typeof annotation.id !== 'string') return;
    const annotationId = annotation.id;
    const color = annotation.color;
    const annotationType = annotation.type;
    if (annotationType === 'highlight' || annotationType === 'underline' || annotationType === 'circle') {
      if (!annotation.range) return;
      stageRectsForSpan(index, stageRect, safeScale, annotation.range).forEach((rect, rectIndex) => {
        canvas.push({
          ...rect,
          kind: 'rect',
          mode: annotationType,
          key: `c:${annotationIndex}:${annotationId}:${rectIndex}`,
          annotationId,
          color,
        });
      });
      return;
    }
    if (annotation.type === 'note') {
      if (!annotation.anchor) return;
      const rects = stageRectsForSpan(index, stageRect, safeScale, annotation.anchor);
      const rect =
        rects[0] ??
        (() => {
          const point = pointInStage(index, stageRect, safeScale, {
            para_idx: annotation.anchor!.para_idx,
            sentence_idx: annotation.anchor!.sentence_idx,
            offset: annotation.anchor!.char_start,
          });
          return point ? { x: point.x, y: point.y - 9, width: 18, height: 18 } : null;
        })();
      if (!rect) return;
      canvas.push({
        kind: 'note',
        key: `n:${annotationIndex}:${annotationId}`,
        annotationId,
        color,
        x: rect.x,
        y: rect.y,
        width: 18,
        height: 18,
      });
      return;
    }
    if (annotation.type === 'connector') {
      if (!annotation.from || !annotation.to) return;
      const from = spanCenterOrStart(index, stageRect, safeScale, annotation.from);
      const to = spanCenterOrStart(index, stageRect, safeScale, annotation.to);
      if (!from || !to) return;
      canvas.push({
        kind: 'connector',
        key: `l:${annotationIndex}:${annotationId}`,
        annotationId,
        color,
        x1: from.x,
        y1: from.y,
        x2: to.x,
        y2: to.y,
      });
      return;
    }
    if (annotation.type === 'pen') {
      const points = (annotation.points ?? [])
        .map((point) =>
          pointInStage(index, stageRect, safeScale, {
            para_idx: point.para_idx,
            sentence_idx: point.sentence_idx,
            offset: point.char_start,
          }),
        )
        .filter((point): point is { x: number; y: number } => point !== null);
      if (points.length < 2) return;
      canvas.push({
        kind: 'pen',
        key: `p:${annotationIndex}:${annotationId}`,
        annotationId,
        color,
        points,
      });
    }
  });

  return {
    width: round(stageRect.width / safeScale),
    height: round(stageRect.height / safeScale),
    canvas,
    grammar: grammarShapes(body, index, stageRect, safeScale, grammarItems),
  };
}
