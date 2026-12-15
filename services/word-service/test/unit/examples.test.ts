import { describe, expect, it } from 'vitest';
import { EXAMPLES_PER_GROUP, groupExamples } from '../../src/query/examples.js';
import type { ExampleRow } from '../../src/query/repository.js';

function example(id: string, sense_no: number | null): ExampleRow {
  return {
    id,
    sense_no,
    sentence_en: `sentence ${id}`,
    sentence_zh: null,
    source: 'wordnet',
    audio_url: null,
    is_pair: false,
  };
}

describe('groupExamples', () => {
  it('按 sense_no 分组，无义项例句进 word_level', () => {
    const grouped = groupExamples([example('1', 1), example('2', null), example('3', 2)]);
    expect(Object.keys(grouped.by_sense)).toEqual(['1', '2']);
    expect(grouped.by_sense['1']?.map((item) => item.example_id)).toEqual(['1']);
    expect(grouped.word_level.map((item) => item.example_id)).toEqual(['2']);
  });

  it('每组最多 5 条（第 6 条起截断）', () => {
    const rows = Array.from({ length: 8 }, (_, index) => example(String(index + 1), 1));
    const grouped = groupExamples(rows);
    expect(grouped.by_sense['1']).toHaveLength(EXAMPLES_PER_GROUP);
    expect(grouped.by_sense['1']?.map((item) => item.example_id)).toEqual(['1', '2', '3', '4', '5']);
  });

  it('word_level 也截断，且字段映射到契约字段名', () => {
    const rows = Array.from({ length: 6 }, (_, index) => example(String(index + 1), null));
    const grouped = groupExamples(rows);
    expect(grouped.word_level).toHaveLength(EXAMPLES_PER_GROUP);
    expect(grouped.word_level[0]).toEqual({
      example_id: '1',
      sentence_en: 'sentence 1',
      sentence_zh: null,
      source: 'wordnet',
      audio_url: null,
      is_pair: false,
    });
  });

  it('空输入返回两个空容器', () => {
    expect(groupExamples([])).toEqual({ by_sense: {}, word_level: [] });
  });
});
