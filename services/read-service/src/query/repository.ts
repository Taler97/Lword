import type { Annotations } from '../domain/canvas.js';

/** 文章元数据（不含 body_json 之外的重字段时也用它）。 */
export type ArticleMeta = {
  id: string;
  article_uid: string;
  title: string;
  body_json: unknown;
  word_count: number;
  level: string | null;
  source: string;
  author: string | null;
  source_url: string | null;
  license: string | null;
  created_at: Date;
  updated_at: Date;
};

export type CanvasRow = {
  canvas_version: number;
  annotations: unknown;
  view_state: unknown;
  updated_at: Date;
};

export type SaveCanvasInput = {
  userId: bigint;
  articleId: string;
  baseVersion: number;
  annotations: Annotations;
  viewState: unknown;
};

export type SaveCanvasResult =
  | { conflict: false; row: CanvasRow }
  | { conflict: true; row: CanvasRow | null };

/**
 * 只读 + 画布读写。一次请求内文章表最多查一次（repo 之上不加缓存层）。
 */
export interface ReadRepository {
  ping(): Promise<void>;
  /** 按等级过滤后的全部文章（排序取决于生词率，因此在应用层排序，不分页下发）。 */
  listArticles(levels: string[]): Promise<ArticleMeta[]>;
  findArticle(articleUid: string): Promise<ArticleMeta | null>;
  getCanvas(userId: bigint, articleId: string): Promise<CanvasRow | null>;
  /** 该用户有画布的文章内部 id 集合（一次查询，避免逐篇查）。 */
  canvasArticleIds(userId: bigint): Promise<Set<string>>;
  saveCanvas(input: SaveCanvasInput): Promise<SaveCanvasResult>;
}
