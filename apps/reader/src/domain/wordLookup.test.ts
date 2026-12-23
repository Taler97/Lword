import { describe, expect, it } from 'vitest';
import {
  formTypeLabel,
  formTypeLabelsForWord,
  isSameLookupTarget,
  isWordInNotebookPage,
  lookupForm,
  lookupTarget,
  tokenAtOffset,
  tokenEndingAtOffset,
  type LookupMatched,
  type LookupTarget,
} from './wordLookup';

const tokens = [
  { text: 'She', start: 0, end: 3 },
  { text: 'recommended', start: 4, end: 15 },
  { text: 'it', start: 16, end: 18 },
];

function matched(overrides: Partial<LookupMatched>): LookupMatched {
  return {
    word_id: 'w_00000001',
    lemma: 'recommend',
    hit: 'form',
    form_type: null,
    freq_band: null,
    freq_rank: null,
    is_lemma: false,
    ...overrides,
  };
}

describe('word lookup helpers', () => {
  it('trims a lookup form and enforces the 1–64 character contract', () => {
    expect(lookupForm('  recommended  ')).toBe('recommended');
    expect(lookupForm('')).toBeNull();
    expect(lookupForm('   ')).toBeNull();
    expect(lookupForm('a'.repeat(64))).toHaveLength(64);
    expect(lookupForm('a'.repeat(65))).toBeNull();
  });

  it('keeps the complete token and its sentence-local UTF-16 span', () => {
    expect(lookupTarget(2, 1, tokens[1])).toEqual({
      paragraphIndex: 2,
      sentenceIndex: 1,
      start: 4,
      end: 15,
      text: 'recommended',
    });
    expect(lookupTarget(0, 0, { text: ' ', start: 3, end: 4 })).toBeNull();
    expect(lookupTarget(0, 0, { text: 'x', start: 4, end: 4 })).toBeNull();
    expect(lookupTarget(0, 0, { text: 'x', start: -1, end: 1 })).toBeNull();
    expect(lookupTarget(0, 0, { text: 'x', start: 0.5, end: 1.5 })).toBeNull();
  });

  it('treats token ends as exclusive for a hit, with an explicit end-at-offset fallback', () => {
    expect(tokenAtOffset(tokens, 4)?.text).toBe('recommended');
    expect(tokenAtOffset(tokens, 14)?.text).toBe('recommended');
    expect(tokenAtOffset(tokens, 15)).toBeNull();
    expect(tokenEndingAtOffset(tokens, 15)?.text).toBe('recommended');
    expect(tokenEndingAtOffset(tokens, 14)).toBeNull();
  });

  it('compares complete targets so a same-offset token from another sentence is not the same target', () => {
    const a: LookupTarget = lookupTarget(0, 0, tokens[1])!;
    expect(isSameLookupTarget(a, { ...a })).toBe(true);
    expect(isSameLookupTarget(a, { ...a, sentenceIndex: 1 })).toBe(false);
    expect(isSameLookupTarget(a, { ...a, text: 'recommend' })).toBe(false);
  });

  it('labels word forms in user language and omits unknown or missing labels', () => {
    expect(formTypeLabel('past')).toBe('过去式');
    expect(formTypeLabel('past_participle')).toBe('过去分词');
    expect(formTypeLabel('present_participle')).toBe('现在分词');
    expect(formTypeLabel('ing')).toBe('现在分词');
    expect(formTypeLabel('third_person_singular')).toBe('第三人称单数');
    expect(formTypeLabel('plural')).toBe('复数');
    expect(formTypeLabel('dual')).toBe('dual');
    expect(formTypeLabel(null)).toBeNull();
  });

  it('keeps all deduplicated form labels for the selected word only', () => {
    const list = [
      matched({ form_type: 'past' }),
      matched({ form_type: 'past_participle' }),
      matched({ word_id: 'w_00000002', lemma: 'recommendation', form_type: 'plural' }),
      matched({ form_type: 'past' }),
    ];
    expect(formTypeLabelsForWord(list, 'w_00000001')).toEqual(['过去式', '过去分词']);
    expect(formTypeLabelsForWord(list, 'w_00000002')).toEqual(['复数']);
    expect(formTypeLabelsForWord(list, 'w_99999999')).toEqual([]);
  });

  it('finds membership only in the page it was given, so callers must check every page', () => {
    const page = {
      items: [{ word_id: 'w_00000002', source: 'reading', added_at: '2026-01-01T00:00:00Z' }],
      page: 1,
      page_size: 100,
      total: 101,
    };
    expect(isWordInNotebookPage(page, 'w_00000002')).toBe(true);
    expect(isWordInNotebookPage(page, 'w_00000001')).toBe(false);
  });
});
