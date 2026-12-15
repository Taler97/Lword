/**
 * Kysely 的库表类型与连接装配。
 *
 * 只声明本服务用到的列（只读服务，不建实体模型、不生成写 API）。
 * 类型上要注意驱动返回形态：`bigint`/`bigint[]` 元素在 node-postgres 里是 **string**，
 * `numeric` 也是 string，`jsonb` 用 unknown（再由 domain 层 zod 校验）。
 */

import { Kysely, PostgresDialect } from 'kysely';
import { Pool } from 'pg';
import type { Config } from '../config.js';

export type WordsTable = {
  id: string;
  word_uid: string;
  lemma: string;
  entry_type: string;
  phonetic_uk: string | null;
  phonetic_us: string | null;
  audio_url: string | null;
  freq_rank: number | null;
  freq_band: number | null;
  tags: unknown;
  senses: unknown;
  forms: unknown;
  form_index: string[] | null;
  root_id: string | null;
  root_status: string;
  root_segments: unknown;
  updated_at: Date;
  deleted_at: Date | null;
};

export type WordExamplesTable = {
  id: string;
  word_id: string;
  sense_no: number | null;
  sentence_en: string;
  sentence_zh: string | null;
  source: string | null;
  audio_url: string | null;
  is_pair: boolean;
  deleted_at: Date | null;
};

export type WordRelationsTable = {
  id: string;
  word_id: string;
  related_word_id: string;
  relation_type: string;
  diff_tag: string | null;
  diff_note: string | null;
  weight: number | null;
  source: string | null;
  confidence: string | null;
  audit_status: string;
  deleted_at: Date | null;
};

export type MorphemesTable = {
  id: string;
  morpheme_uid: string;
  text: string;
  kind: string;
  meaning_zh: string | null;
  origin: string | null;
};

export interface Database {
  words: WordsTable;
  word_examples: WordExamplesTable;
  word_relations: WordRelationsTable;
  morphemes: MorphemesTable;
}

export type Db = Kysely<Database>;

/** 连接池：上限、语句超时都在这里定，避免 Kysely 之外的第二个执行通道。 */
export function createPool(config: Config): Pool {
  return new Pool({
    connectionString: config.databaseUrl,
    max: config.databasePoolMax,
    idleTimeoutMillis: 30_000,
    statement_timeout: config.dbStatementTimeoutMs,
    application_name: 'word-service',
  });
}

/**
 * 由已有的 pg Pool 建 Kysely：Kysely 只负责编译 SQL，连接与超时仍归 Pool。
 * 测试里也是这条路径（自带 search_path 的 Pool 直接包一层）。
 */
export function createDb(pool: Pool): Db {
  return new Kysely<Database>({ dialect: new PostgresDialect({ pool }) });
}
