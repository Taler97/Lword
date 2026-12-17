/** Wire types shared by the read-service contracts and the reader UI. */

export interface ApiEnvelope<T> {
  code: number;
  message: string;
  data: T;
  details?: unknown;
}

export interface SentenceToken {
  text: string;
  start: number;
  end: number;
  lemma: string;
  word_uid?: string | null;
}

export interface ArticleSentence {
  text: string;
  tokens?: SentenceToken[];
}

export interface ArticleParagraph {
  sentences: ArticleSentence[];
}

export interface ArticleBody {
  version: 1;
  paragraphs: ArticleParagraph[];
}

export interface Article {
  article_uid: string;
  title: string;
  level: string | null;
  word_count: number;
  author?: string | null;
  source_url?: string | null;
  license?: string | null;
  created_at?: string | null;
  updated_at?: string | null;
  body: ArticleBody;
  canvas_version?: number;
  canvas_updated_at?: string | null;
}

/** Alias used by the reader resources hook. Same wire shape as Article. */
export type ArticleDetail = Article;

export interface ArticleListItem {
  article_uid: string;
  title: string;
  level: string | null;
  word_count: number;
  distinct_lemma_count?: number;
  new_word_count?: number;
  new_word_rate?: number | null;
  readability: string | null;
  in_comfort_band?: boolean | null;
  author?: string | null;
  source_url?: string | null;
  license?: string | null;
  has_canvas: boolean;
  estimated_minutes?: number | null;
}

export interface ArticleListData {
  items: ArticleListItem[];
  total: number;
  page: number;
  page_size: number;
  cache?: { degraded?: boolean; computed_at?: string | null } | null;
}

/** A logical point in the immutable article body (all offsets are UTF-16). */
export interface GrammarPoint {
  para_idx: number;
  sentence_idx: number;
  offset: number;
}

export interface GrammarAnchor {
  start: GrammarPoint;
  end: GrammarPoint;
}

export interface GrammarLabel {
  tag: string;
  /** UTF-16 offsets relative to GrammarItem.text, inclusive start, exclusive end. */
  start: number;
  end: number;
}

export interface GrammarItem {
  item_id: string;
  anchor: GrammarAnchor;
  text_hash: string;
  parser_version: string;
  translation_zh: string;
  labels: GrammarLabel[];
  /** Backend may include extra harmless fields. */
  [key: string]: unknown;
}

export interface GrammarLayer {
  version: 1;
  parser_version: string;
  items: GrammarItem[];
  stale_item_count?: number;
  [key: string]: unknown;
}

export type CanvasColor =
  | 'yellow'
  | 'green'
  | 'blue'
  | 'pink'
  | 'purple'
  | 'red'
  | 'orange';

export type CanvasAnnotationType =
  | 'highlight'
  | 'underline'
  | 'circle'
  | 'note'
  | 'connector'
  | 'pen';

/** Wire anchor used by canvas ranges/connectors (not the grammar anchor). */
export interface CanvasRangeAnchor {
  para_idx: number;
  sentence_idx: number;
  char_start: number;
  char_end: number;
}

export interface CanvasPoint {
  para_idx: number;
  sentence_idx: number;
  char_start: number;
}

export interface CanvasAnnotation {
  id: string;
  type: CanvasAnnotationType;
  color: CanvasColor;
  range?: CanvasRangeAnchor;
  anchor?: CanvasRangeAnchor;
  from?: CanvasRangeAnchor;
  to?: CanvasRangeAnchor;
  points?: CanvasPoint[];
  text?: string;
  created_at?: string;
  updated_at?: string;
  [key: string]: unknown;
}

export interface CanvasAnnotationSet {
  version: 1;
  items: CanvasAnnotation[];
}

export interface CanvasViewState {
  scale?: number;
  offset_x?: number;
  offset_y?: number;
  [key: string]: unknown;
}

export interface CanvasPayload {
  canvas_version: number;
  annotations: CanvasAnnotationSet;
  view_state: CanvasViewState;
  updated_at: string | null;
}

export interface CanvasPutResult {
  canvas_version: number;
  updated_at: string;
}

export interface LoginData {
  access_token: string;
  refresh_token?: string;
  token_type?: string;
  expires_in?: number;
  refresh_expires_in?: number;
  user?: { user_id: string; email?: string; nickname?: string | null; created_at?: string };
}
