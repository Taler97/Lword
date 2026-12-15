import type { Kysely } from 'kysely';
import { sql, type Database } from './db.js';
import type { ArticleMeta, CanvasRow, ReadRepository, SaveCanvasInput, SaveCanvasResult } from './repository.js';

const ARTICLE_COLUMNS = [
  'id',
  'article_uid',
  'title',
  'body_json',
  'word_count',
  'level',
  'source',
  'author',
  'source_url',
  'license',
  'created_at',
  'updated_at',
] as const;

const CANVAS_COLUMNS = ['canvas_version', 'annotations', 'view_state', 'updated_at'] as const;

function isUniqueViolation(error: unknown): boolean {
  return typeof error === 'object' && error !== null && (error as { code?: string }).code === '23505';
}

export class KyselyReadRepository implements ReadRepository {
  constructor(private readonly db: Kysely<Database>) {}

  async ping(): Promise<void> {
    await sql`select 1`.execute(this.db);
  }

  async listArticles(levels: string[]): Promise<ArticleMeta[]> {
    let query = this.db.selectFrom('articles').select(ARTICLE_COLUMNS);
    if (levels.length > 0) {
      query = query.where('level', 'in', levels);
    }
    const rows = await query.execute();
    return rows as unknown as ArticleMeta[];
  }

  async findArticle(articleUid: string): Promise<ArticleMeta | null> {
    const row = await this.db
      .selectFrom('articles')
      .select(ARTICLE_COLUMNS)
      .where('article_uid', '=', articleUid)
      .executeTakeFirst();
    return (row as unknown as ArticleMeta | undefined) ?? null;
  }

  async getCanvas(userId: bigint, articleId: string): Promise<CanvasRow | null> {
    const row = await this.db
      .selectFrom('user_article_canvases')
      .select(CANVAS_COLUMNS)
      .where('user_id', '=', String(userId))
      .where('article_id', '=', articleId)
      .executeTakeFirst();
    return (row as unknown as CanvasRow | undefined) ?? null;
  }

  async canvasArticleIds(userId: bigint): Promise<Set<string>> {
    const rows = await this.db
      .selectFrom('user_article_canvases')
      .select('article_id')
      .where('user_id', '=', String(userId))
      .execute();
    return new Set(rows.map((row) => row.article_id));
  }

  /**
   * 乐观锁：`canvas_version = base_version` 才更新，版本自增 1。
   * base_version=0 表示首次创建；并发首建撞唯一约束时按冲突处理（返回当前行）。
   */
  async saveCanvas(input: SaveCanvasInput): Promise<SaveCanvasResult> {
    const userId = String(input.userId);
    const updated = await this.db
      .updateTable('user_article_canvases')
      .set({
        canvas_version: sql<number>`canvas_version + 1`,
        annotations: input.annotations,
        view_state: input.viewState,
      })
      .where('user_id', '=', userId)
      .where('article_id', '=', input.articleId)
      .where('canvas_version', '=', input.baseVersion)
      .returning(CANVAS_COLUMNS)
      .executeTakeFirst();

    if (updated) {
      return { conflict: false, row: updated as unknown as CanvasRow };
    }

    if (input.baseVersion === 0) {
      try {
        const inserted = await this.db
          .insertInto('user_article_canvases')
          .values({
            user_id: userId,
            article_id: input.articleId,
            canvas_version: 1,
            annotations: input.annotations,
            view_state: input.viewState,
          })
          .returning(CANVAS_COLUMNS)
          .executeTakeFirstOrThrow();
        return { conflict: false, row: inserted as unknown as CanvasRow };
      } catch (error) {
        if (!isUniqueViolation(error)) {
          throw error;
        }
      }
    }

    return { conflict: true, row: await this.getCanvas(input.userId, input.articleId) };
  }
}
