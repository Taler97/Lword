import { describe, expect, it } from 'vitest';
import {
  MAX_GRAMMAR_TEXT_LENGTH,
  MIN_GRAMMAR_TEXT_LENGTH,
  grammarTagKind,
  validateGrammarTextLength,
} from './grammar';

describe('validateGrammarTextLength', () => {
  it('accepts the 1–2000 UTF-16 character boundary inclusively', () => {
    expect(MIN_GRAMMAR_TEXT_LENGTH).toBe(1);
    expect(MAX_GRAMMAR_TEXT_LENGTH).toBe(2000);
    expect(validateGrammarTextLength('a')).toBeNull();
    expect(validateGrammarTextLength('a'.repeat(2000))).toBeNull();
  });

  it('explains an empty selection without making a network request', () => {
    expect(validateGrammarTextLength('')).toContain('选中文本为空');
  });

  it('rejects 2001 characters and tells the user the actual count', () => {
    const error = validateGrammarTextLength('a'.repeat(2001));
    expect(error).toContain('2001/2000');
    expect(error).toContain('过长');
  });

  it('counts UTF-16 code units, matching the wire offsets', () => {
    // One emoji is two UTF-16 code units in JavaScript and in the contract.
    expect(validateGrammarTextLength('😀'.repeat(1000))).toBeNull();
    expect(validateGrammarTextLength('😀'.repeat(1000) + 'a')).toContain('2001/2000');
  });
});

describe('grammarTagKind', () => {
  it('distinguishes component tags, clause tags and server extras', () => {
    expect(grammarTagKind('主语')).toBe('component');
    expect(grammarTagKind('宾语从句')).toBe('clause');
    expect(grammarTagKind('将来完成时')).toBe('other');
  });
});
