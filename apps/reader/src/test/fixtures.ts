import type {
  Article,
  ArticleBody,
  CanvasPayload,
  GrammarAnchor,
  GrammarItem,
  GrammarLayer,
} from '../types';

/**
 * Deliberately has adjacent sentences with no separator. This is the shape the
 * server contract gives us; the UI must never invent spaces or trim text when
 * it rebuilds an L2 request from the body.
 */
export const testBody: ArticleBody = {
  version: 1,
  paragraphs: [
    {
      sentences: [{ text: 'Alpha one jumps over.' }, { text: 'Beta two is here.' }],
    },
    { sentences: [{ text: 'Gamma three is last.' }] },
  ],
};

export const testArticle: Article = {
  article_uid: 'a1',
  title: 'A Small Article',
  level: 'B1',
  word_count: 9,
  author: 'Reader Test',
  body: testBody,
  canvas_version: 3,
  canvas_updated_at: '2026-01-01T00:00:00.000Z',
};

export const baseCanvas: CanvasPayload = {
  canvas_version: 3,
  annotations: { version: 1, items: [] },
  view_state: { scale: 1, offset_x: 0, offset_y: 0 },
  updated_at: '2026-01-01T00:00:00.000Z',
};

export const firstParagraphAnchor: GrammarAnchor = {
  start: { para_idx: 0, sentence_idx: 0, offset: 0 },
  end: { para_idx: 0, sentence_idx: 1, offset: 'Beta two is here.'.length },
};

export const firstSentenceAnchor: GrammarAnchor = {
  start: { para_idx: 0, sentence_idx: 0, offset: 0 },
  end: { para_idx: 0, sentence_idx: 0, offset: 'Alpha one jumps over.'.length },
};

export const firstGrammarItem: GrammarItem = {
  item_id: 'g1',
  anchor: firstParagraphAnchor,
  text_hash: 'hash-g1',
  parser_version: 'parser-v1',
  translation_zh: '第一项翻译',
  labels: [
    { tag: '主语', start: 0, end: 5 },
    { tag: '谓语', start: 10, end: 15 },
    { tag: '宾语', start: 26, end: 29 },
  ],
};

export const firstGrammarLayer: GrammarLayer = {
  version: 1,
  parser_version: 'parser-v1',
  items: [firstGrammarItem],
  stale_item_count: 0,
};

/** A complete fresh payload for every test that may hand it to a reducer. */
export function clone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}
