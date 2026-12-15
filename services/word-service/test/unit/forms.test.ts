import { describe, expect, it } from 'vitest';
import { Codes, AppError } from '../../src/http/errors.js';
import {
  compareCandidates,
  isAmbiguous,
  normalizeForm,
  normalizeQuery,
  toHalfWidth,
  type NormalizeCandidate,
} from '../../src/domain/forms.js';

function candidate(partial: Partial<NormalizeCandidate> = {}): NormalizeCandidate {
  return {
    word_id: 'w_00001234',
    lemma: 'see',
    hit: 'lemma',
    form_type: null,
    freq_band: 1,
    freq_rank: 120,
    ...partial,
  };
}

describe('toHalfWidth', () => {
  it('全角字母与数字转半角，全角空格转空格', () => {
    expect(toHalfWidth('ｒｅｃｏｒｄ')).toBe('record');
    expect(toHalfWidth('ｗｏｒｄ　１２')).toBe('word 12');
  });

  it('中文标点与汉字保持不变', () => {
    expect(toHalfWidth('记录，档案。')).toBe('记录，档案。');
  });
});

describe('normalizeForm', () => {
  it('去首尾标点并小写', () => {
    expect(normalizeForm('Record.')).toBe('record');
    expect(normalizeForm('  SAW  ')).toBe('saw');
    expect(normalizeForm('“left”')).toBe('left');
    expect(normalizeForm('(saw)')).toBe('saw');
  });

  it('弯撇号按撇号处理（保留内部撇号）', () => {
    expect(normalizeForm('Left’s')).toBe("left's");
    expect(normalizeForm('left`s')).toBe("left's");
  });

  it('折叠内部空白但不拆词', () => {
    expect(normalizeForm('ice   cream')).toBe('ice cream');
    expect(normalizeForm('ｓｅｅ')).toBe('see');
  });
});

describe('normalizeQuery', () => {
  it('空串或纯标点抛 10001', () => {
    for (const bad of ['', '   ', '...', '“”']) {
      expect(() => normalizeQuery(bad, 'word_id')).toThrowError(AppError);
      try {
        normalizeQuery(bad, 'word_id');
      } catch (error) {
        expect((error as AppError).code).toBe(Codes.INVALID_PARAM);
        expect((error as AppError).message).toBe('word_id must not be empty');
      }
    }
  });

  it('超过 64 字符抛 10001', () => {
    expect(() => normalizeQuery('a'.repeat(65), 'lemma')).toThrowError(/lemma must be at most 64 characters/);
    expect(normalizeQuery('a'.repeat(64), 'lemma')).toHaveLength(64);
  });
});

describe('compareCandidates', () => {
  it('词频优先：变形 see(120) 排在名词 saw(4100) 前', () => {
    const see = candidate({ word_id: 'w_00001234', lemma: 'see', hit: 'form', form_type: 'past', freq_rank: 120 });
    const saw = candidate({ word_id: 'w_00005678', lemma: 'saw', hit: 'lemma', freq_rank: 4100, freq_band: 2 });
    expect([saw, see].sort(compareCandidates).map((item) => item.lemma)).toEqual(['see', 'saw']);
  });

  it('同词频时 lemma 优先于 form', () => {
    const asForm = candidate({ word_id: 'w_00000777', lemma: 'leave', hit: 'form', form_type: 'past', freq_rank: 300 });
    const asLemma = candidate({ word_id: 'w_00000778', lemma: 'left', hit: 'lemma', freq_rank: 300 });
    expect([asForm, asLemma].sort(compareCandidates).map((item) => item.hit)).toEqual(['lemma', 'form']);
  });

  it('freq_rank 为空排最后，末位按 word_id 稳定排序', () => {
    const unknown = candidate({ word_id: 'w_00000009', freq_rank: null, freq_band: null });
    const known = candidate({ word_id: 'w_00000002', freq_rank: 5 });
    const tie = candidate({ word_id: 'w_00000001', freq_rank: 5 });
    expect([unknown, known, tie].sort(compareCandidates).map((item) => item.word_id)).toEqual([
      'w_00000001',
      'w_00000002',
      'w_00000009',
    ]);
  });
});

describe('isAmbiguous', () => {
  it('前两条同 freq_band 才算歧义', () => {
    const leave = candidate({ word_id: 'w_00000777', lemma: 'leave', hit: 'form', freq_rank: 300, freq_band: 1 });
    const left = candidate({ word_id: 'w_00000778', lemma: 'left', hit: 'lemma', freq_rank: 400, freq_band: 1 });
    const see = candidate({ word_id: 'w_00001234', lemma: 'see', hit: 'form', freq_rank: 120, freq_band: 1 });
    const saw = candidate({ word_id: 'w_00005678', lemma: 'saw', hit: 'lemma', freq_rank: 4100, freq_band: 2 });

    expect(isAmbiguous([leave, left])).toBe(true);
    expect(isAmbiguous([see, saw])).toBe(false);
    expect(isAmbiguous([see])).toBe(false);
    expect(isAmbiguous([])).toBe(false);
  });
});
