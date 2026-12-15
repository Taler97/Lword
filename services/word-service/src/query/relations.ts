import { parseSenses } from '../domain/senses.js';
import type { RelationRow } from './repository.js';

export type RelationItem = {
  word_id: string;
  lemma: string;
  phonetic_uk: string | null;
  pos: string | null;
  gloss_zh: string | null;
  diff_tag: string | null;
  diff_note: string | null;
  weight: number | null;
  confidence: number | null;
};

export type RelationGroups = {
  synonyms: RelationItem[];
  antonyms: RelationItem[];
  lookalikes: RelationItem[];
};

const BUCKETS = {
  synonym: 'synonyms',
  antonym: 'antonyms',
  lookalike: 'lookalikes',
} as const satisfies Record<string, keyof RelationGroups>;

type RelationType = keyof typeof BUCKETS;

function isRelationType(value: string): value is RelationType {
  return Object.prototype.hasOwnProperty.call(BUCKETS, value);
}

/** 按 relation_type 分组；同一关联词重复出现时只留第一条（SQL 已按权重降序）。 */
export function groupRelations(rows: RelationRow[]): RelationGroups {
  const groups: RelationGroups = { synonyms: [], antonyms: [], lookalikes: [] };
  const seen = new Set<string>();

  for (const row of rows) {
    if (!isRelationType(row.relation_type)) {
      continue;
    }
    const bucket = BUCKETS[row.relation_type];
    const key = `${bucket}:${row.word_uid}`;
    if (seen.has(key)) {
      continue;
    }
    seen.add(key);
    const first = parseSenses(row.senses)[0];
    groups[bucket].push({
      word_id: row.word_uid,
      lemma: row.lemma,
      phonetic_uk: row.phonetic_uk,
      pos: first?.pos ?? null,
      gloss_zh: first?.zh ?? null,
      diff_tag: row.diff_tag,
      diff_note: row.diff_note,
      weight: row.weight,
      confidence: row.confidence === null ? null : Number(row.confidence),
    });
  }

  return groups;
}
