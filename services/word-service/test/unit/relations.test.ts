import { describe, expect, it } from 'vitest';
import { groupRelations } from '../../src/query/relations.js';
import type { RelationRow } from '../../src/query/repository.js';

function relation(partial: Partial<RelationRow> & Pick<RelationRow, 'related_word_id' | 'relation_type'>): RelationRow {
  return {
    diff_tag: null,
    diff_note: null,
    weight: null,
    confidence: null,
    word_uid: partial.related_word_id,
    lemma: partial.related_word_id,
    phonetic_uk: null,
    senses: [],
    ...partial,
  };
}

describe('groupRelations', () => {
  it('按类型分桶，confidence 转数字', () => {
    const groups = groupRelations([
      relation({ related_word_id: 'w_00000091', relation_type: 'synonym', confidence: '0.91', weight: 80 }),
      relation({ related_word_id: 'w_00000401', relation_type: 'lookalike', weight: 60 }),
      relation({ related_word_id: 'w_00000222', relation_type: 'antonym' }),
    ]);
    expect(groups.synonyms.map((item) => item.word_id)).toEqual(['w_00000091']);
    expect(groups.synonyms[0]?.confidence).toBe(0.91);
    expect(groups.lookalikes[0]?.confidence).toBeNull();
    expect(groups.antonyms).toHaveLength(1);
  });

  it('未知类型丢弃（避免契约外字段外泄）', () => {
    const groups = groupRelations([relation({ related_word_id: 'w_00000003', relation_type: 'hypernym' })]);
    expect(groups).toEqual({ synonyms: [], antonyms: [], lookalikes: [] });
  });

  it('同一 relation 目标去重（正向 + 反向 lookalike 合并）', () => {
    const groups = groupRelations([
      relation({ related_word_id: 'w_00000401', relation_type: 'lookalike', weight: 60 }),
      relation({ related_word_id: 'w_00000401', relation_type: 'lookalike', weight: 60 }),
      relation({ related_word_id: 'w_00000401', relation_type: 'synonym', weight: 70 }),
    ]);
    expect(groups.lookalikes).toHaveLength(1);
    expect(groups.synonyms).toHaveLength(1);
  });

  it('pos / gloss_zh 取首个义项', () => {
    const groups = groupRelations([
      relation({
        related_word_id: 'w_00000091',
        relation_type: 'synonym',
        senses: [{ no: 1, pos: 'n.', zh: '编年史' }],
      }),
    ]);
    expect(groups.synonyms[0]).toMatchObject({ pos: 'n.', gloss_zh: '编年史' });
  });
});
