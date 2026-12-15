import { Pool } from 'pg';
import type { Config } from '../config.js';
import type {
  CandidateRow,
  ExampleRow,
  MorphemeRow,
  RelationRow,
  SearchPage,
  SearchRow,
  WordRepository,
  WordRow,
} from './repository.js';

const WORD_COLUMNS = `id::text AS id, word_uid, lemma, entry_type, phonetic_uk, phonetic_us,
       audio_url, freq_rank, freq_band, tags, senses, forms,
       root_id::text AS root_id, root_status, root_segments, updated_at`;

const WORD_UID_PATTERN = /^w_\d{8}$/;
const NUMERIC_ID_PATTERN = /^\d+$/;

/** LIKE 通配符转义：用户输入里的 % _ \ 不能当通配符用。 */
export function escapeLike(input: string): string {
  return input.replace(/[\\%_]/g, '\\$&');
}

export function createPool(config: Config): Pool {
  return new Pool({
    connectionString: config.databaseUrl,
    max: config.databasePoolMax,
    idleTimeoutMillis: 30_000,
    statement_timeout: config.dbStatementTimeoutMs,
    application_name: 'word-service',
  });
}

/** 只发 SELECT；不引 query builder，SQL 全部手写（设计稿 §2.7）。 */
export class PgWordRepository implements WordRepository {
  constructor(private readonly pool: Pool) {}

  async ping(): Promise<void> {
    await this.pool.query('SELECT 1');
  }

  async findWord(ref: string): Promise<WordRow | null> {
    const numericId = NUMERIC_ID_PATTERN.test(ref) ? ref : null;
    const result = await this.pool.query<WordRow>(
      `SELECT ${WORD_COLUMNS}
         FROM words
        WHERE deleted_at IS NULL
          AND (word_uid = $1 OR ($2::bigint IS NOT NULL AND id = $2::bigint))
        LIMIT 1`,
      [ref, numericId],
    );
    return result.rows[0] ?? null;
  }

  async findWordByLemma(lemma: string): Promise<WordRow | null> {
    const result = await this.pool.query<WordRow>(
      `SELECT ${WORD_COLUMNS}
         FROM words
        WHERE deleted_at IS NULL AND lower(lemma) = $1
        LIMIT 1`,
      [lemma],
    );
    return result.rows[0] ?? null;
  }

  async findWordsByRefs(refs: string[]): Promise<WordRow[]> {
    if (refs.length === 0) {
      return [];
    }
    const uids = refs.filter((ref) => WORD_UID_PATTERN.test(ref));
    const ids = refs.filter((ref) => NUMERIC_ID_PATTERN.test(ref));
    const result = await this.pool.query<WordRow>(
      `SELECT ${WORD_COLUMNS}
         FROM words
        WHERE deleted_at IS NULL
          AND (word_uid = ANY($1::text[]) OR id = ANY($2::bigint[]))`,
      [uids, ids],
    );
    return result.rows;
  }

  async findExamples(wordId: string): Promise<ExampleRow[]> {
    const result = await this.pool.query<ExampleRow>(
      `SELECT id::text AS id, sense_no, sentence_en, sentence_zh, source, audio_url, is_pair
         FROM word_examples
        WHERE word_id = $1::bigint AND deleted_at IS NULL
        ORDER BY sense_no NULLS LAST, id`,
      [wordId],
    );
    return result.rows;
  }

  async findRelations(wordId: string): Promise<RelationRow[]> {
    // lookalike 只存一条（约束要求 word_id < related_word_id），所以反方向也要查一次
    const result = await this.pool.query<RelationRow>(
      `SELECT r.related_word_id::text AS related_word_id, r.relation_type,
              r.diff_tag, r.diff_note, r.weight, r.confidence::text AS confidence,
              w.word_uid, w.lemma, w.phonetic_uk, w.senses
         FROM word_relations r
         JOIN words w ON w.id = r.related_word_id AND w.deleted_at IS NULL
        WHERE r.word_id = $1::bigint
          AND r.deleted_at IS NULL
          AND r.audit_status NOT IN ('rejected', 'superseded')
       UNION ALL
       SELECT r.word_id::text, r.relation_type,
              r.diff_tag, r.diff_note, r.weight, r.confidence::text,
              w.word_uid, w.lemma, w.phonetic_uk, w.senses
         FROM word_relations r
         JOIN words w ON w.id = r.word_id AND w.deleted_at IS NULL
        WHERE r.related_word_id = $1::bigint
          AND r.relation_type = 'lookalike'
          AND r.deleted_at IS NULL
          AND r.audit_status NOT IN ('rejected', 'superseded')
        ORDER BY relation_type, weight DESC, related_word_id`,
      [wordId],
    );
    return result.rows;
  }

  async findMorpheme(morphemeId: string): Promise<MorphemeRow | null> {
    const result = await this.pool.query<MorphemeRow>(
      `SELECT morpheme_uid, text, kind, meaning_zh, origin
         FROM morphemes WHERE id = $1::bigint`,
      [morphemeId],
    );
    return result.rows[0] ?? null;
  }

  async findCandidates(form: string, limit: number): Promise<CandidateRow[]> {
    const result = await this.pool.query<CandidateRow>(
      `SELECT id::text AS id, word_uid, lemma, freq_rank, freq_band,
              CASE WHEN lower(lemma) = $1 THEN 'lemma' ELSE 'form' END AS hit,
              (SELECT elem->>'type' FROM jsonb_array_elements(words.forms) AS elem
                WHERE elem->>'norm' = $1 OR lower(elem->>'form') = $1
                LIMIT 1) AS form_type
         FROM words
        WHERE deleted_at IS NULL
          AND ($1 = ANY(form_index) OR lower(lemma) = $1)
        LIMIT $2`,
      [form, limit],
    );
    return result.rows;
  }

  async search(query: string, limit: number, offset: number): Promise<SearchPage> {
    const prefix = `${escapeLike(query)}%`;
    const rows = await this.pool.query<SearchRow>(
      `WITH matches AS (
         SELECT w.id, w.word_uid, w.lemma, w.entry_type, w.phonetic_uk, w.phonetic_us,
                w.senses, w.freq_rank, w.freq_band, 0 AS lvl
           FROM words w
          WHERE w.deleted_at IS NULL AND lower(w.lemma) = $1
         UNION ALL
         SELECT w.id, w.word_uid, w.lemma, w.entry_type, w.phonetic_uk, w.phonetic_us,
                w.senses, w.freq_rank, w.freq_band, 1 AS lvl
           FROM words w
          WHERE w.deleted_at IS NULL AND lower(w.lemma) LIKE $2 ESCAPE '\\'
         UNION ALL
         SELECT w.id, w.word_uid, w.lemma, w.entry_type, w.phonetic_uk, w.phonetic_us,
                w.senses, w.freq_rank, w.freq_band, 2 AS lvl
           FROM words w
          WHERE w.deleted_at IS NULL AND $1 = ANY(w.form_index)
       ), dedup AS (
         SELECT DISTINCT ON (id) * FROM matches ORDER BY id, lvl
       )
       SELECT id::text AS id, word_uid, lemma, entry_type, phonetic_uk, phonetic_us,
              senses, freq_rank, freq_band, lvl
         FROM dedup
        ORDER BY lvl, freq_rank ASC NULLS LAST, word_uid
        LIMIT $3 OFFSET $4`,
      [query, prefix, limit, offset],
    );
    const counted = await this.pool.query<{ total: number }>(
      `SELECT count(DISTINCT w.id)::int AS total
         FROM words w
        WHERE w.deleted_at IS NULL
          AND (lower(w.lemma) = $1 OR lower(w.lemma) LIKE $2 ESCAPE '\\' OR $1 = ANY(w.form_index))`,
      [query, prefix],
    );
    return { rows: rows.rows, total: counted.rows[0]?.total ?? 0 };
  }
}
