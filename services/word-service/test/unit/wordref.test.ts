import { describe, expect, it } from 'vitest';
import { deriveWordRef } from '../../src/domain/wordref.js';

describe('deriveWordRef', () => {
  it('取首个义项的 pos 与中文释义', () => {
    expect(
      deriveWordRef({
        word_uid: 'w_00000042',
        lemma: 'record',
        phonetic_uk: '/ˈrekɔːd/',
        phonetic_us: '/ˈrekərd/',
        senses: [
          { no: 2, pos: 'v.', zh: '记录' },
          { no: 1, pos: 'n.', zh: '记录；档案' },
        ],
      }),
    ).toEqual({
      word_id: 'w_00000042',
      lemma: 'record',
      phonetic_uk: '/ˈrekɔːd/',
      phonetic_us: '/ˈrekərd/',
      pos: 'v.',
      gloss_zh: '记录',
    });
  });

  it('义项缺失时 pos 与 gloss_zh 为 null', () => {
    expect(
      deriveWordRef({
        word_uid: 'w_00009999',
        lemma: 'zzz',
        phonetic_uk: null,
        phonetic_us: null,
        senses: [],
      }),
    ).toEqual({
      word_id: 'w_00009999',
      lemma: 'zzz',
      phonetic_uk: null,
      phonetic_us: null,
      pos: null,
      gloss_zh: null,
    });
  });
});
