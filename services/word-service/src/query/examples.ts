import type { ExampleRow } from './repository.js';

/** 单义项 / word_level 各最多 5 条，防异常行撑爆响应（设计稿 §2.3）。 */
export const EXAMPLES_PER_GROUP = 5;

export type ExampleItem = {
  example_id: string;
  sentence_en: string;
  sentence_zh: string | null;
  source: string | null;
  is_pair: boolean;
  audio_url: string | null;
};

export type GroupedExamples = {
  by_sense: Record<string, ExampleItem[]>;
  word_level: ExampleItem[];
};

export function groupExamples(rows: ExampleRow[]): GroupedExamples {
  const bySense: Record<string, ExampleItem[]> = {};
  const wordLevel: ExampleItem[] = [];

  for (const row of rows) {
    const item: ExampleItem = {
      example_id: row.id,
      sentence_en: row.sentence_en,
      sentence_zh: row.sentence_zh,
      source: row.source,
      is_pair: row.is_pair,
      audio_url: row.audio_url,
    };
    if (row.sense_no === null) {
      if (wordLevel.length < EXAMPLES_PER_GROUP) {
        wordLevel.push(item);
      }
      continue;
    }
    const key = String(row.sense_no);
    const bucket = bySense[key] ?? [];
    if (bucket.length < EXAMPLES_PER_GROUP) {
      bucket.push(item);
    }
    bySense[key] = bucket;
  }

  return { by_sense: bySense, word_level: wordLevel };
}
