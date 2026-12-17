import { Kysely, PostgresDialect, sql, type ColumnType } from 'kysely';
import pg from 'pg';
import type { Config } from '../config.js';

/**
 * 表类型（`db/baseline/05-svc_read.sql`）。
 * bigint 在 pg 驱动里是 **string**，照实写，不假装是 number。
 */
type TimestampColumn = ColumnType<Date, string | Date | undefined, string | Date>;

export type ArticlesTable = {
  id: ColumnType<string, never, never>;
  article_uid: string;
  title: string;
  body_json: ColumnType<unknown, unknown, unknown>;
  word_count: number;
  lemma_index: ColumnType<unknown, unknown, unknown>;
  level: string | null;
  source: string;
  created_at: TimestampColumn;
  updated_at: TimestampColumn;
  author: string | null;
  source_url: string | null;
  license: string | null;
};

export type UserArticleCanvasesTable = {
  id: ColumnType<string, never, never>;
  user_id: ColumnType<string, string, never>;
  article_id: ColumnType<string, string, never>;
  canvas_version: ColumnType<number, number | undefined, number>;
  annotations: ColumnType<unknown, unknown, unknown>;
  view_state: ColumnType<unknown, unknown, unknown>;
  created_at: TimestampColumn;
  updated_at: TimestampColumn;
};

export type ReadingLogsTable = {
  id: ColumnType<string, never, never>;
  article_id: ColumnType<string, string, never>;
  user_id: ColumnType<string, string, never>;
  started_at: TimestampColumn;
  finished_at: ColumnType<Date | null, string | Date | null | undefined, string | Date | null>;
  lookup_count: number;
  new_word_rate_snapshot: ColumnType<string | null, string | null | undefined, string | null>;
  created_at: TimestampColumn;
};

export type GrammarParseCacheTable = {
  text_hash: string;
  parser_version: string;
  result_json: ColumnType<unknown, unknown, unknown>;
  created_at: TimestampColumn;
};

export type UserArticleGrammarItemsTable = {
  id: ColumnType<string, never, never>;
  item_id: string;
  user_id: ColumnType<string, string, never>;
  article_id: ColumnType<string, string, never>;
  anchor: ColumnType<unknown, unknown, unknown>;
  anchor_hash: string;
  text_hash: string;
  parser_version: string;
  result_json: ColumnType<unknown, unknown, unknown>;
  created_at: TimestampColumn;
  updated_at: TimestampColumn;
};

export type Database = {
  articles: ArticlesTable;
  user_article_canvases: UserArticleCanvasesTable;
  reading_logs: ReadingLogsTable;
  grammar_parse_cache: GrammarParseCacheTable;
  user_article_grammar_items: UserArticleGrammarItemsTable;
};

export function createPool(config: Config): pg.Pool {
  const pool = new pg.Pool({
    connectionString: config.databaseUrl,
    max: config.databasePoolMax,
    statement_timeout: config.dbStatementTimeoutMs,
  });
  return pool;
}

export function createDb(pool: pg.Pool): Kysely<Database> {
  return new Kysely<Database>({
    dialect: new PostgresDialect({ pool }),
  });
}

export { sql };
