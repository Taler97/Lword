import { describe, expect, it } from 'vitest';
import {
  collectTokens,
  distinctLemmas,
  parseBody,
  sentenceLength,
  wordCount,
  type ArticleBody,
} from '../../src/domain/body.js';

export function makeBody(tokens: Array<[text: string, lemma: string, wordUid: string | null]>): ArticleBody {
  const text = tokens.map(([tokenText]) => tokenText).join(' ');
  let cursor = 0;
  const mapped = tokens.map(([tokenText, lemma, wordUid]) => {
    const start = text.indexOf(tokenText, cursor);
    cursor = start + tokenText.length;
    return { text: tokenText, start, end: start + tokenText.length, lemma, word_uid: wordUid };
  });
  return { version: 1, paragraphs: [{ sentences: [{ text, tokens: mapped }] }] };
}

describe('parseBody', () => {
  it('坏数据返回空 body，不抛错', () => {
    expect(parseBody(null).paragraphs).toEqual([]);
    expect(parseBody({ paragraphs: 'nope' }).paragraphs).toEqual([]);
    expect(parseBody({ paragraphs: [{ sentences: [{ text: 'hi' }] }] }).paragraphs[0].sentences[0].tokens).toEqual([]);
  });

  it('合法数据原样解析', () => {
    const body = makeBody([['The', 'the', 'w_00000001']]);
    expect(parseBody(body).paragraphs).toHaveLength(1);
  });
});

describe('distinctLemmas', () => {
  it('按 lemma 去重并累加出现次数', () => {
    const body = makeBody([
      ['the', 'the', 'w_00000001'],
      ['dog', 'dog', 'w_00000002'],
      ['the', 'the', 'w_00000001'],
    ]);
    const lemmas = distinctLemmas(collectTokens(body));
    expect(lemmas).toHaveLength(2);
    expect(lemmas.find((fact) => fact.lemma === 'the')?.count).toBe(2);
  });

  it('同一 lemma 先 OOV 后命中 uid 时升级 wordUid', () => {
    const body = makeBody([
      ['Were', 'were', null],
      ['were', 'were', 'w_00000009'],
    ]);
    const lemmas = distinctLemmas(collectTokens(body));
    expect(lemmas).toHaveLength(1);
    expect(lemmas[0].wordUid).toBe('w_00000009');
  });

  it('空 lemma 不计入（标点被引擎标成空串时）', () => {
    const body = makeBody([
      [',', '', null],
      ['dog', 'dog', 'w_00000002'],
    ]);
    expect(distinctLemmas(collectTokens(body))).toHaveLength(1);
  });
});

describe('sentenceLength / wordCount', () => {
  it('句子不存在返回 null', () => {
    const body = makeBody([['dog', 'dog', 'w_00000002']]);
    expect(sentenceLength(body, 0, 0)).toBe(body.paragraphs[0].sentences[0].text.length);
    expect(sentenceLength(body, 1, 0)).toBeNull();
    expect(sentenceLength(body, 0, 3)).toBeNull();
  });

  it('wordCount 只数非空 token', () => {
    const body = makeBody([
      ['dog', 'dog', 'w_00000002'],
      [' ', '', null],
    ]);
    expect(wordCount(body)).toBe(1);
  });
});
