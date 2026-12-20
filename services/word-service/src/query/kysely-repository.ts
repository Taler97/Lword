/**
 * Kysely 实现：查询全部走类型化 builder，只在 SQL 函数/运算符表达不了的地方
 * 用 `sql` 片段（`lower(lemma) = ?`、jsonb 子查询、`sense_no nulls last`）。
 *
 * 只发 SELECT，没有 insert/update/delete 路径。
 */

import { sql } from 'kysely';
import type { Db } from './db.js';
import type {
  CandidateRow,
  ExampleRow,
  MorphemeRow,
  RelationRow,
  SearchPage,
  SearchRow,
  WordBandRow,
  WordRepository,
  WordRow,
} from './repository.js';

const WORD_COLUMNS = [
  'id',
  'word_uid',
  'lemma',
  'entry_type',
  'phonetic_uk',
  'phonetic_us',
  'audio_url',
  'freq_rank',
  'freq_band',
  'tags',
  'senses',
  'forms',
  'root_id',
  'root_status',
  'root_segments',
  'updated_at',
] as const;

const WORD_UID_PATTERN = /^w_\d{8}$/;
const NUMERIC_ID_PATTERN = /^\d+$/;
const HIDDEN_AUDIT = ['rejected', 'superseded'];

/** LIKE 通配符转义：用户输入里的 % _ \ 不能当通配符用。 */
export function escapeLike(input: string): string {
  return input.replace(/[\\%_]/g, '\\$&');
}

/** 关系排序：类型 → 权重降序 → id 数值升序（与库里的 UNION ALL + ORDER BY 同义）。 */
function sortRelations(rows: RelationRow[]): RelationRow[] {
  return rows.sort((a, b) => {
    if (a.relation_type !== b.relation_type) {
      return a.relation_type < b.relation_type ? -1 : 1;
    }
    const aw = a.weight ?? -1;
    const bw = b.weight ?? -1;
    if (aw !== bw) {
      return bw - aw;
    }
    return Number(a.related_word_id) - Number(b.related_word_id);
  });
}

export class KyselyWordRepository implements WordRepository {
  constructor(private readonly db: Db) {}

  async ping(): Promise<void> {
    await sql`select 1`.execute(this.db);
  }

  async findWord(ref: string): Promise<WordRow | null> {
    const byId = NUMERIC_ID_PATTERN.test(ref);
    const query = this.db
      .selectFrom('words')
      .select(WORD_COLUMNS)
      .where('deleted_at', 'is', null)
      .where((eb) =>
        byId
          ? eb.or([eb('word_uid', '=', ref), sql<boolean>`id = ${ref}::bigint`])
          : eb('word_uid', '=', ref),
      )
      .limit(1);

    const row = await query.executeTakeFirst();
    return (row as WordRow | undefined) ?? null;
  }

  async findWordByLemma(lemma: string): Promise<WordRow | null> {
    const row = await this.db
      .selectFrom('words')
      .select(WORD_COLUMNS)
      .where('deleted_at', 'is', null)
      .where(sql<boolean>`lower(lemma) = ${lemma}`)
      .limit(1)
      .executeTakeFirst();

    return (row as WordRow | undefined) ?? null;
  }

  async findWordsByRefs(refs: string[]): Promise<WordRow[]> {
    if (refs.length === 0) {
      return [];
    }
    const uids = refs.filter((ref) => WORD_UID_PATTERN.test(ref));
    const ids = refs.filter((ref) => NUMERIC_ID_PATTERN.test(ref));
    const rows: WordRow[] = [];

    if (uids.length > 0) {
      rows.push(
        ...((await this.db
          .selectFrom('words')
          .select(WORD_COLUMNS)
          .where('deleted_at', 'is', null)
          .where('word_uid', 'in', uids)
          .execute()) as WordRow[]),
      );
    }
    if (ids.length > 0) {
      rows.push(
        ...((await this.db
          .selectFrom('words')
          .select(WORD_COLUMNS)
          .where('deleted_at', 'is', null)
          .where(sql<boolean>`id::text = any(${sql.val(ids)}::text[])`)
          .execute()) as WordRow[]),
      );
    }
    return rows;
  }

  async findWordBands(refs: string[]): Promise<WordBandRow[]> {
    if (refs.length === 0) {
      return [];
    }
    const rows = await this.db
      .selectFrom('words')
      .select(['word_uid', 'freq_band'])
      .where('deleted_at', 'is', null)
      .where('word_uid', 'in', refs)
      .execute();
    return rows;
  }

  async findExamples(wordId: string): Promise<ExampleRow[]> {
    const rows = await this.db
      .selectFrom('word_examples')
      .select(['id', 'sense_no', 'sentence_en', 'sentence_zh', 'source', 'audio_url', 'is_pair'])
      .where('word_id', '=', wordId)
      .where('deleted_at', 'is', null)
      .orderBy(sql`sense_no nulls last`)
      .orderBy('id')
      .execute();

    return rows as ExampleRow[];
  }

  async findRelations(wordId: string): Promise<RelationRow[]> {
    // lookalike 只存一条（约束要求 word_id < related_word_id），反方向也要查一次；
    // 同/反义同样只保证 word_id < related_word_id，反向查询不能只查 lookalike
    const forward = this.db
      .selectFrom('word_relations as r')
      .innerJoin('words as w', 'w.id', 'r.related_word_id')
      .select([
        'r.related_word_id',
        'r.relation_type',
        'r.diff_tag',
        'r.diff_note',
        'r.weight',
        'r.confidence',
        'w.word_uid',
        'w.lemma',
        'w.phonetic_uk',
        'w.senses',
      ])
      .where('r.word_id', '=', wordId)
      .where('r.deleted_at', 'is', null)
      .where('r.audit_status', 'not in', HIDDEN_AUDIT)
      .where('w.deleted_at', 'is', null);

    const backward = this.db
      .selectFrom('word_relations as r')
      .innerJoin('words as w', 'w.id', 'r.word_id')
      .select([
        'r.word_id as related_word_id',
        'r.relation_type',
        'r.diff_tag',
        'r.diff_note',
        'r.weight',
        'r.confidence',
        'w.word_uid',
        'w.lemma',
        'w.phonetic_uk',
        'w.senses',
      ])
      .where('r.related_word_id', '=', wordId)
      .where('r.relation_type', 'in', ['lookalike', 'synonym', 'antonym'])
      .where('r.deleted_at', 'is', null)
      .where('r.audit_status', 'not in', HIDDEN_AUDIT)
      .where('w.deleted_at', 'is', null);

    const [forwardRows, backwardRows] = await Promise.all([forward.execute(), backward.execute()]);
    return sortRelations([...(forwardRows as RelationRow[]), ...(backwardRows as RelationRow[])]);
  }

  async findMorpheme(morphemeId: string): Promise<MorphemeRow | null> {
    const row = await this.db
      .selectFrom('morphemes')
      .select(['morpheme_uid', 'text', 'kind', 'meaning_zh', 'origin'])
      .where('id', '=', morphemeId)
      .executeTakeFirst();

    return (row as MorphemeRow | undefined) ?? null;
  }

  async findCandidates(form: string, limit: number): Promise<CandidateRow[]> {
    const hit = sql<string>`case when lower(words.lemma) = ${form} then 'lemma' else 'form' end`;
    const formType = sql<string | null>`(
      select elem->>'type' from jsonb_array_elements(words.forms) as elem
       where elem->>'norm' = ${form} or lower(elem->>'form') = ${form}
       limit 1)`;

    const rows = await this.db
      .selectFrom('words')
      .select(['id', 'word_uid', 'lemma', 'freq_rank', 'freq_band'])
      .select([hit.as('hit'), formType.as('form_type')])
      .where('deleted_at', 'is', null)
      .where((eb) =>
        eb.or([sql<boolean>`${form} = any(form_index)`, sql<boolean>`lower(lemma) = ${form}`]),
      )
      .limit(limit)
      .execute();

    return rows as CandidateRow[];
  }

  async search(query: string, limit: number, offset: number): Promise<SearchPage> {
    const prefix = `${escapeLike(query)}%`;
    const base = this.db.selectFrom('words').select(WORD_COLUMNS).where('deleted_at', 'is', null);

    // exact(0) → prefix(1) → 词形命中(2)：同一 id 只保留最优一条，再按层级/词频排序
    const matches = base
      .select(sql<number>`0`.as('lvl'))
      .where(sql<boolean>`lower(lemma) = ${query}`)
      .unionAll(
        base
          .select(sql<number>`1`.as('lvl'))
          .where(sql<boolean>`lower(lemma) like ${prefix} escape '\\'`),
      )
      .unionAll(
        base.select(sql<number>`2`.as('lvl')).where(sql<boolean>`${query} = any(form_index)`),
      );

    const grouped = matches.as('m');
    const groupBy = [
      'm.id',
      'm.word_uid',
      'm.lemma',
      'm.entry_type',
      'm.phonetic_uk',
      'm.phonetic_us',
      'm.senses',
      'm.freq_rank',
      'm.freq_band',
    ] as const;

    const rows = await this.db
      .selectFrom(grouped)
      .select(groupBy)
      .select((eb) => eb.fn.min('m.lvl').as('lvl'))
      .groupBy(groupBy)
      .orderBy('lvl')
      .orderBy(sql`freq_rank asc nulls last`)
      .orderBy('word_uid')
      .limit(limit)
      .offset(offset)
      .execute();

    const counted = await this.db
      .selectFrom(grouped)
      .select((eb) => eb.fn.count('m.id').distinct().as('total'))
      .executeTakeFirst();

    return {
      rows: rows as unknown as SearchRow[],
      total: Number(counted?.total ?? 0),
    };
  }
}
