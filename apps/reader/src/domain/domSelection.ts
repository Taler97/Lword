import { normalizeSelection, type NormalizedSelection } from './anchor';
import type { ArticleBody, GrammarPoint } from '../types';

function clamp(value: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, value));
}

/**
 * Read a native browser Range against the real L0 DOM and turn it into the
 * logical selection unit. We only use DOM offsets to locate the first/last
 * touched characters; the request text is then rebuilt from `body`.
 *
 * Returns null for a collapsed selection or one that touches no article text.
 */
export function selectionFromDom(
  root: HTMLElement,
  body: ArticleBody,
  range: Range | null,
): NormalizedSelection | null {
  if (!range || range.collapsed) return null;

  let first: GrammarPoint | null = null;
  let last: GrammarPoint | null = null;
  const sentences = root.querySelectorAll<HTMLElement>('[data-l0-body]');

  for (const bodyElement of Array.from(sentences)) {
    const textNode = bodyElement.firstChild;
    if (!textNode || textNode.nodeType !== Node.TEXT_NODE) continue;
    const text = textNode as Text;
    const length = text.data.length;
    if (length === 0) continue;

    const sentenceElement = bodyElement.closest<HTMLElement>('[data-sentence]');
    const paragraphElement = bodyElement.closest<HTMLElement>('[data-para]');
    const paraIdx = Number(paragraphElement?.dataset.para);
    const sentenceIdx = Number(sentenceElement?.dataset.sentence);
    if (!Number.isInteger(paraIdx) || !Number.isInteger(sentenceIdx)) continue;

    let start: number;
    let end: number;
    try {
      if (range.startContainer === text) {
        start = range.startOffset;
      } else if (range.comparePoint(text, 0) === 0) {
        start = 0;
      } else {
        continue;
      }

      if (range.endContainer === text) {
        end = range.endOffset;
      } else if (range.comparePoint(text, length) === 0) {
        end = length;
      } else {
        continue;
      }
    } catch {
      continue;
    }

    start = clamp(start, 0, length);
    end = clamp(end, 0, length);
    if (end <= start) continue;
    if (!first) first = { para_idx: paraIdx, sentence_idx: sentenceIdx, offset: start };
    last = { para_idx: paraIdx, sentence_idx: sentenceIdx, offset: end };
  }

  if (!first || !last) return null;
  return normalizeSelection(body, { start: first, end: last });
}

/**
 * The data-sentence / data-para pair that owns a DOM point inside L0 text.
 * Used by selection change listeners to ignore selections in chrome/sidebars.
 */
export function articlePointElement(root: HTMLElement, node: Node | null): HTMLElement | null {
  if (!node) return null;
  const element = node.nodeType === Node.ELEMENT_NODE ? (node as Element) : node.parentElement;
  if (!element || !root.contains(element)) return null;
  return element.closest<HTMLElement>('[data-l0-body]');
}
