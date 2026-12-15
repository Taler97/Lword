import { z } from 'zod';
import { notFound } from '../http/errors.js';
import { parseForms, parseSenses, parseTags, type Sense } from '../domain/senses.js';
import { deriveWordRef, type WordRef } from '../domain/wordref.js';
import { groupExamples, type GroupedExamples } from './examples.js';
import { groupRelations, type RelationGroups } from './relations.js';
import type { WordRepository } from './repository.js';

export type WordDetail = {
  word_id: string;
  lemma: string;
  entry_type: string;
  phonetic_uk: string | null;
  phonetic_us: string | null;
  audio_url: string | null;
  freq_rank: number | null;
  freq_band: number | null;
  tags: string[];
  senses: Sense[];
  examples: GroupedExamples;
  forms: Array<{ form: string; type: string | null }>;
  root: {
    morpheme_uid: string;
    text: string;
    kind: string;
    meaning_zh: string | null;
    origin: string | null;
    segments: string[];
  } | null;
  relations: RelationGroups;
  updated_at: string;
};

const SegmentsSchema = z.array(z.string());

function parseSegments(raw: unknown): string[] {
  const parsed = SegmentsSchema.safeParse(raw);
  return parsed.success ? parsed.data : [];
}

/**
 * 词条详情：4 条 SQL 应用层拼装（words / examples / relations / morphemes），不做 N+1。
 * 缓存由调用方负责，这里只保证「没有就查」。
 */
export async function loadWordDetail(repo: WordRepository, ref: string): Promise<WordDetail> {
  const word = await repo.findWord(ref);
  if (!word) {
    throw notFound();
  }

  const [examples, relations] = await Promise.all([
    repo.findExamples(word.id),
    repo.findRelations(word.id),
  ]);
  const root =
    word.root_status === 'done' && word.root_id !== null
      ? await repo.findMorpheme(word.root_id)
      : null;
  const senses = parseSenses(word.senses);

  return {
    word_id: word.word_uid,
    lemma: word.lemma,
    entry_type: word.entry_type,
    phonetic_uk: word.phonetic_uk,
    phonetic_us: word.phonetic_us,
    audio_url: word.audio_url,
    freq_rank: word.freq_rank,
    freq_band: word.freq_band,
    tags: parseTags(word.tags),
    senses,
    examples: groupExamples(examples),
    forms: parseForms(word.forms).map((item) => ({ form: item.form, type: item.type ?? null })),
    root: root
      ? {
          morpheme_uid: root.morpheme_uid,
          text: root.text,
          kind: root.kind,
          meaning_zh: root.meaning_zh,
          origin: root.origin,
          segments: parseSegments(word.root_segments),
        }
      : null,
    relations: groupRelations(relations),
    updated_at: word.updated_at.toISOString(),
  };
}

export type SearchResult = {
  items: WordRef[];
  page: number;
  page_size: number;
  total: number;
};

export async function searchWords(
  repo: WordRepository,
  params: { query: string; page: number; pageSize: number },
): Promise<SearchResult> {
  const offset = (params.page - 1) * params.pageSize;
  const { rows, total } = await repo.search(params.query, params.pageSize, offset);
  const items = rows.map((row) =>
    deriveWordRef({
      word_uid: row.word_uid,
      lemma: row.lemma,
      phonetic_uk: row.phonetic_uk,
      phonetic_us: row.phonetic_us,
      senses: parseSenses(row.senses),
    }),
  );
  return { items, page: params.page, page_size: params.pageSize, total };
}
