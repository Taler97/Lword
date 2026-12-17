import type { Kysely } from 'kysely';
import {
  overlaps,
  parseGrammarAnchor,
  type GrammarAnchor,
  type GrammarResult,
  type GrammarStoredItem,
} from '../domain/grammar.js';
import { sql, type Database } from './db.js';

export type GrammarCacheKey = { textHash: string; parserVersion: string };

export type ReplaceGrammarInput = {
  userId: bigint;
  articleId: string;
  itemId: string;
  anchor: GrammarAnchor;
  anchorHash: string;
  textHash: string;
  parserVersion: string;
  resultJson: GrammarResult;
  /**
   * 在事务里、拿到锁并重新读取正文后调用；anchor 非法时抛 GrammarValidationError。
   * 仓库不直接依赖 selector，便于契约测试用内存实现。
   */
  verifyBody: (bodyJson: unknown) => void;
};

export type DeleteGrammarInput = {
  userId: bigint;
  articleId: string;
  itemId: string;
};

export interface GrammarRepository {
  getCache(key: GrammarCacheKey): Promise<unknown | null>;
  putCache(key: GrammarCacheKey, resultJson: GrammarResult): Promise<void>;
  listItems(userId: bigint, articleId: string): Promise<GrammarStoredItem[]>;
  /** 同一用户 × 文章的短事务：锁 → 重读正文并验证 → 删所有相交项 → 插新项 → 读回。 */
  replaceOverlapping(
    input: ReplaceGrammarInput,
  ): Promise<{ bodyJson: unknown; rows: GrammarStoredItem[] }>;
  /** 同一把锁下的删除 + 读回；不存在的 item 也正常返回整层。 */
  deleteItem(input: DeleteGrammarInput): Promise<GrammarStoredItem[]>;
}

export class GrammarArticleMissingError extends Error {
  constructor() {
    super('article not found');
    this.name = 'GrammarArticleMissingError';
  }
}

/** 仅用于未注入 grammar 仓库的旧测试 / 工具：真实调用会显式失败，不静默假装成功。 */
export class UnavailableGrammarRepository implements GrammarRepository {
  private fail(): never {
    throw new Error('grammar repository is not configured');
  }

  async getCache(): Promise<unknown | null> {
    return this.fail();
  }

  async putCache(): Promise<void> {
    this.fail();
  }

  async listItems(): Promise<GrammarStoredItem[]> {
    return this.fail();
  }

  async replaceOverlapping(): Promise<{ bodyJson: unknown; rows: GrammarStoredItem[] }> {
    return this.fail();
  }

  async deleteItem(): Promise<GrammarStoredItem[]> {
    return this.fail();
  }
}

const ITEM_COLUMNS = ['item_id', 'anchor', 'text_hash', 'parser_version', 'result_json'] as const;

async function readItems(
  executor: Kysely<Database>,
  userId: string,
  articleId: string,
): Promise<GrammarStoredItem[]> {
  const rows = await executor
    .selectFrom('user_article_grammar_items')
    .select(ITEM_COLUMNS)
    .where('user_id', '=', userId)
    .where('article_id', '=', articleId)
    .execute();
  return rows as unknown as GrammarStoredItem[];
}

async function lockArticleGrammar(
  executor: Kysely<Database>,
  userId: string,
  articleId: string,
): Promise<void> {
  const lockKey = `grammar:${userId}:${articleId}`;
  await sql`select pg_advisory_xact_lock(hashtextextended(${lockKey}, 0))`.execute(executor);
}

export class KyselyGrammarRepository implements GrammarRepository {
  constructor(private readonly db: Kysely<Database>) {}

  async getCache(key: GrammarCacheKey): Promise<unknown | null> {
    const row = await this.db
      .selectFrom('grammar_parse_cache')
      .select('result_json')
      .where('text_hash', '=', key.textHash)
      .where('parser_version', '=', key.parserVersion)
      .executeTakeFirst();
    return row ? row.result_json : null;
  }

  async putCache(key: GrammarCacheKey, resultJson: GrammarResult): Promise<void> {
    await this.db
      .insertInto('grammar_parse_cache')
      .values({
        text_hash: key.textHash,
        parser_version: key.parserVersion,
        result_json: resultJson,
      })
      .onConflict((conflict) =>
        conflict.columns(['text_hash', 'parser_version']).doUpdateSet({ result_json: resultJson }),
      )
      .execute();
  }

  async listItems(userId: bigint, articleId: string): Promise<GrammarStoredItem[]> {
    return readItems(this.db, String(userId), articleId);
  }

  async replaceOverlapping(
    input: ReplaceGrammarInput,
  ): Promise<{ bodyJson: unknown; rows: GrammarStoredItem[] }> {
    const userId = String(input.userId);
    return this.db.transaction().execute(async (trx) => {
      await lockArticleGrammar(trx, userId, input.articleId);
      const article = await trx
        .selectFrom('articles')
        .select(['id', 'body_json'])
        .where('id', '=', input.articleId)
        .executeTakeFirst();
      if (!article) {
        throw new GrammarArticleMissingError();
      }
      // 必须使用事务中重读的正文验证：LLM 等待期间正文可能已经变化。
      input.verifyBody(article.body_json);

      const existing = await readItems(trx, userId, input.articleId);
      const toDelete = existing
        .filter((row) => {
          const oldAnchor = parseGrammarAnchor(row.anchor);
          return oldAnchor !== null && overlaps(oldAnchor, input.anchor);
        })
        .map((row) => row.item_id);

      if (toDelete.length > 0) {
        await trx
          .deleteFrom('user_article_grammar_items')
          .where('user_id', '=', userId)
          .where('article_id', '=', input.articleId)
          .where('item_id', 'in', toDelete)
          .execute();
      }

      await trx
        .insertInto('user_article_grammar_items')
        .values({
          item_id: input.itemId,
          user_id: userId,
          article_id: input.articleId,
          anchor: input.anchor,
          anchor_hash: input.anchorHash,
          text_hash: input.textHash,
          parser_version: input.parserVersion,
          result_json: input.resultJson,
        })
        .execute();

      const rows = await readItems(trx, userId, input.articleId);
      return { bodyJson: article.body_json, rows };
    });
  }

  async deleteItem(input: DeleteGrammarInput): Promise<GrammarStoredItem[]> {
    const userId = String(input.userId);
    return this.db.transaction().execute(async (trx) => {
      await lockArticleGrammar(trx, userId, input.articleId);
      await trx
        .deleteFrom('user_article_grammar_items')
        .where('user_id', '=', userId)
        .where('article_id', '=', input.articleId)
        .where('item_id', '=', input.itemId)
        .execute();
      return readItems(trx, userId, input.articleId);
    });
  }
}
