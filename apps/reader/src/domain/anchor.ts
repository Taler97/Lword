import type { ArticleBody, GrammarAnchor, GrammarLabel, GrammarPoint } from '../types';

export interface GrammarTextSegment {
  para_idx: number;
  sentence_idx: number;
  offset_start: number;
  offset_end: number;
  text: string;
  /** Offset of this segment inside the concatenated grammar text. */
  text_start: number;
}

export interface GrammarText {
  text: string;
  segments: GrammarTextSegment[];
}

export interface ArticleRange {
  para_idx: number;
  sentence_idx: number;
  char_start: number;
  char_end: number;
}

export function sentenceText(body: ArticleBody, para_idx: number, sentence_idx: number): string | null {
  return body.paragraphs[para_idx]?.sentences[sentence_idx]?.text ?? null;
}

export function isValidGrammarPoint(body: ArticleBody, point: GrammarPoint): boolean {
  if (!point || !Number.isInteger(point.para_idx) || !Number.isInteger(point.sentence_idx)) return false;
  if (!Number.isInteger(point.offset)) return false;
  const text = sentenceText(body, point.para_idx, point.sentence_idx);
  return text !== null && point.offset >= 0 && point.offset <= text.length;
}

/** Reading-order comparison of grammar points. Never includes paragraph separators. */
export function compareGrammarPoints(a: GrammarPoint, b: GrammarPoint): number {
  if (a.para_idx !== b.para_idx) return a.para_idx - b.para_idx;
  if (a.sentence_idx !== b.sentence_idx) return a.sentence_idx - b.sentence_idx;
  return a.offset - b.offset;
}

export function grammarPointKey(point: GrammarPoint): string {
  return `${point.para_idx}:${point.sentence_idx}:${point.offset}`;
}

export function grammarAnchorKey(anchor: GrammarAnchor): string {
  return `${grammarPointKey(anchor.start)}-${grammarPointKey(anchor.end)}`;
}

export function clampPoint(body: ArticleBody, point: GrammarPoint): GrammarPoint | null {
  const text = sentenceText(body, point.para_idx, point.sentence_idx);
  if (text === null) return null;
  return { ...point, offset: Math.max(0, Math.min(point.offset, text.length)) };
}

/**
 * Rebuild the exact grammar text from the immutable article body.
 *
 * Concatenation is deliberately raw: no trim, no space insertion, and no
 * paragraph separator. The returned segments are reusable for label mapping.
 */
export function readGrammarText(
  body: ArticleBody,
  anchor: GrammarAnchor,
): GrammarText | null {
  if (!isValidGrammarPoint(body, anchor.start) || !isValidGrammarPoint(body, anchor.end)) return null;
  if (compareGrammarPoints(anchor.start, anchor.end) > 0) return null;

  const segments: GrammarTextSegment[] = [];
  let text = '';
  for (let p = anchor.start.para_idx; p <= anchor.end.para_idx; p += 1) {
    const paragraph = body.paragraphs[p];
    if (!paragraph) return null;
    for (let s = 0; s < paragraph.sentences.length; s += 1) {
      if (p === anchor.start.para_idx && s < anchor.start.sentence_idx) continue;
      if (p === anchor.end.para_idx && s > anchor.end.sentence_idx) break;
      const source = paragraph.sentences[s].text;
      const from = p === anchor.start.para_idx && s === anchor.start.sentence_idx ? anchor.start.offset : 0;
      const to = p === anchor.end.para_idx && s === anchor.end.sentence_idx ? anchor.end.offset : source.length;
      if (from < 0 || to > source.length || from > to) return null;
      const piece = source.slice(from, to);
      if (piece.length > 0) {
        segments.push({
          para_idx: p,
          sentence_idx: s,
          offset_start: from,
          offset_end: to,
          text: piece,
          text_start: text.length,
        });
      }
      text += piece;
    }
  }
  return { text, segments };
}

export function buildAnchorForSentence(
  body: ArticleBody,
  para_idx: number,
  sentence_idx: number,
): GrammarAnchor | null {
  const text = sentenceText(body, para_idx, sentence_idx);
  if (text === null) return null;
  return {
    start: { para_idx, sentence_idx, offset: 0 },
    end: { para_idx, sentence_idx, offset: text.length },
  };
}

export function buildAnchorForParagraph(body: ArticleBody, para_idx: number): GrammarAnchor | null {
  const paragraph = body.paragraphs[para_idx];
  if (!paragraph || paragraph.sentences.length === 0) return null;
  const last = paragraph.sentences.length - 1;
  return {
    start: { para_idx, sentence_idx: 0, offset: 0 },
    end: { para_idx, sentence_idx: last, offset: paragraph.sentences[last].text.length },
  };
}

export interface NormalizedSelectionSuccess {
  kind: 'sentence' | 'paragraph';
  anchor: GrammarAnchor;
  text: string;
  /** False when normalization had to widen the native selection. */
  wasWhole: boolean;
}

export interface NormalizedSelectionCrossParagraph {
  kind: 'cross-paragraph';
  message: string;
}

export interface NormalizedSelectionEmpty {
  kind: 'empty';
}

export type NormalizedSelection =
  | NormalizedSelectionSuccess
  | NormalizedSelectionCrossParagraph
  | NormalizedSelectionEmpty;

/**
 * Turn a native selection's logical endpoints into the exact L2 anchor unit.
 * Same sentence → the whole sentence. Multiple sentences in one paragraph →
 * the whole paragraph. Across paragraphs → a prompt, with no invented anchor.
 */
export function normalizeSelection(
  body: ArticleBody,
  selection: { start: GrammarPoint; end: GrammarPoint },
): NormalizedSelection {
  const { start, end } = selection;
  if (!isValidGrammarPoint(body, start) || !isValidGrammarPoint(body, end)) {
    return { kind: 'empty' };
  }
  const order = compareGrammarPoints(start, end);
  if (order === 0) return { kind: 'empty' };
  const first = order < 0 ? start : end;
  const last = order < 0 ? end : start;

  if (first.para_idx !== last.para_idx) {
    return {
      kind: 'cross-paragraph',
      message: '选区跨段了，请在同一段内重新选择；跨段语法请分开拆分。',
    };
  }

  if (first.sentence_idx === last.sentence_idx) {
    const anchor = buildAnchorForSentence(body, first.para_idx, first.sentence_idx);
    if (!anchor) return { kind: 'empty' };
    const text = readGrammarText(body, anchor)?.text ?? '';
    if (!text) return { kind: 'empty' };
    return {
      kind: 'sentence',
      anchor,
      text,
      wasWhole: first.offset === 0 && last.offset === sentenceText(body, first.para_idx, first.sentence_idx)?.length,
    };
  }

  const anchor = buildAnchorForParagraph(body, first.para_idx);
  if (!anchor) return { kind: 'empty' };
  const paragraph = body.paragraphs[first.para_idx];
  const firstText = paragraph.sentences[0].text;
  const lastText = paragraph.sentences[paragraph.sentences.length - 1].text;
  const wasWhole =
    first.sentence_idx === 0 &&
    first.offset === 0 &&
    last.sentence_idx === paragraph.sentences.length - 1 &&
    last.offset === lastText.length;
  const text = readGrammarText(body, anchor)?.text ?? '';
  if (!text) return { kind: 'empty' };
  return {
    kind: 'paragraph',
    anchor,
    text,
    wasWhole: wasWhole && firstText.length >= 0,
  };
}

/**
 * Map a label (relative to item.text) across sentence boundaries back to
 * article coordinates, splitting at each sentence. Offsets are UTF-16 and
 * ranges are [start, end). Invalid or out-of-bounds labels return [].
 */
export function mapLabelToArticleRanges(
  body: ArticleBody,
  itemAnchor: GrammarAnchor,
  label: Pick<GrammarLabel, 'start' | 'end'>,
): ArticleRange[] {
  const grammarText = readGrammarText(body, itemAnchor);
  if (!grammarText) return [];
  if (
    !Number.isInteger(label.start) ||
    !Number.isInteger(label.end) ||
    label.start < 0 ||
    label.end <= label.start ||
    label.end > grammarText.text.length
  ) {
    return [];
  }

  const ranges: ArticleRange[] = [];
  for (const segment of grammarText.segments) {
    const segmentEnd = segment.text_start + segment.text.length;
    const overlapStart = Math.max(label.start, segment.text_start);
    const overlapEnd = Math.min(label.end, segmentEnd);
    if (overlapStart < overlapEnd) {
      ranges.push({
        para_idx: segment.para_idx,
        sentence_idx: segment.sentence_idx,
        char_start: segment.offset_start + (overlapStart - segment.text_start),
        char_end: segment.offset_start + (overlapEnd - segment.text_start),
      });
    }
  }
  return ranges;
}

export function labelRangeKey(range: ArticleRange): string {
  return `${range.para_idx}:${range.sentence_idx}:${range.char_start}-${range.char_end}`;
}

export function anchorFromLabelTarget(
  body: ArticleBody,
  target: unknown,
): GrammarAnchor | null {
  if (!target || typeof target !== 'object') return null;
  const value = target as Partial<GrammarAnchor>;
  if (!value.start || !value.end) return null;
  const anchor = { start: value.start, end: value.end };
  return isValidGrammarPoint(body, anchor.start) &&
    isValidGrammarPoint(body, anchor.end) &&
    compareGrammarPoints(anchor.start, anchor.end) < 0
    ? anchor
    : null;
}

export function countUtf16Length(text: string): number {
  return text.length;
}
