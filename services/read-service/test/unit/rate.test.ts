import { describe, expect, it } from 'vitest';
import {
  classifyRate,
  compareNewest,
  compareRecommended,
  computeRate,
  inComfortBand,
  upperBoundRate,
  type StatesView,
} from '../../src/domain/rate.js';
import type { LemmaFact } from '../../src/domain/body.js';

function lemma(name: string, wordUid: string | null, count = 1): LemmaFact {
  return { lemma: name, wordUid, count };
}

function learned(...uids: string[]): StatesView {
  return new Map(uids.map((uid) => [uid, { last_result: 'good' as const }]));
}

/** 生成 n 个已学词元（uid 顺序编号）+ 指定数量的生词。 */
function article(n: number, newCount: number): { lemmas: LemmaFact[]; states: StatesView } {
  const lemmas: LemmaFact[] = [];
  const states: StatesView = new Map();
  for (let index = 0; index < n; index += 1) {
    const uid = `w_${String(index + 1).padStart(8, '0')}`;
    lemmas.push(lemma(`lemma_${index}`, uid));
    if (index >= newCount) {
      states.set(uid, { last_result: 'good' });
    }
    // index < newCount 的词元没有状态 → 从未学过
  }
  return { lemmas, states };
}

describe('生词率黄金用例（设计稿 §2.11）', () => {
  it('#1 3 个词元 0 生词 → rate=0，easy', () => {
    const lemmas = [lemma('a', 'w_00000001'), lemma('b', 'w_00000002'), lemma('c', 'w_00000003')];
    const counts = computeRate(lemmas, learned('w_00000001', 'w_00000002', 'w_00000003'));
    expect(counts.new_word_rate).toBe(0);
    expect(classifyRate(counts.new_word_rate)).toBe('easy');
  });

  it('#2 100 词元 3 生词 → 0.03 easy（边界右闭）', () => {
    const { lemmas, states } = article(100, 3);
    const counts = computeRate(lemmas, states);
    expect(counts.new_word_rate).toBe(0.03);
    expect(classifyRate(counts.new_word_rate)).toBe('easy');
  });

  it('#3 100 词元 4 生词 → 0.04 moderate', () => {
    const { lemmas, states } = article(100, 4);
    expect(computeRate(lemmas, states).new_word_rate).toBe(0.04);
    expect(classifyRate(0.04)).toBe('moderate');
  });

  it('#4 100 词元 8 生词 → 0.08 challenging', () => {
    const { lemmas, states } = article(100, 8);
    expect(computeRate(lemmas, states).new_word_rate).toBe(0.08);
    expect(classifyRate(0.08)).toBe('challenging');
  });

  it('#5 100 词元 13 生词 → 0.13 hard', () => {
    const { lemmas, states } = article(100, 13);
    expect(computeRate(lemmas, states).new_word_rate).toBe(0.13);
    expect(classifyRate(0.13)).toBe('hard');
  });

  it('#6 OOV 计入分子与分母', () => {
    const lemmas = [
      lemma('were', null),
      lemma('bravely', null),
      lemma('the', 'w_00000001'),
      lemma('dog', 'w_00000002'),
    ];
    const counts = computeRate(lemmas, learned('w_00000001', 'w_00000002'));
    expect(counts.distinct_lemma_count).toBe(4);
    expect(counts.oov_lemma_count).toBe(2);
    expect(counts.new_word_count).toBe(2);
    expect(counts.new_word_rate).toBe(0.5);
  });

  it('#7 again 与 OOV 重复出现只按词元去重计 1', () => {
    // distinctLemmas 已去重；这里直接验证 again 语义 + 与 OOV 不重复计数
    const lemmas = [lemma('went', 'w_00000001'), lemma('were', null)];
    const states: StatesView = new Map([['w_00000001', { last_result: 'again' }]]);
    const counts = computeRate(lemmas, states);
    expect(counts.failed_lemma_count).toBe(1);
    expect(counts.oov_lemma_count).toBe(1);
    expect(counts.new_word_count).toBe(2);
    expect(counts.distinct_lemma_count).toBe(2);
  });

  it('#8 states 缺项按「从未学过」计', () => {
    const lemmas = [lemma('a', 'w_00000001'), lemma('b', 'w_00000002')];
    const counts = computeRate(lemmas, learned('w_00000001'));
    expect(counts.unknown_state_lemma_count).toBe(1);
    expect(counts.new_word_count).toBe(1);
  });

  it('#9 空文章 → rate=null（不是 0）', () => {
    const counts = computeRate([], new Map());
    expect(counts.distinct_lemma_count).toBe(0);
    expect(counts.new_word_rate).toBeNull();
    expect(classifyRate(null)).toBeNull();
    expect(inComfortBand(null)).toBe(false);
  });
});

describe('分级边界（右闭）', () => {
  it('每个边界都取右侧区间', () => {
    expect(classifyRate(0)).toBe('easy');
    expect(classifyRate(0.03)).toBe('easy');
    expect(classifyRate(0.0301)).toBe('moderate');
    expect(classifyRate(0.07)).toBe('moderate');
    expect(classifyRate(0.0701)).toBe('challenging');
    expect(classifyRate(0.12)).toBe('challenging');
    expect(classifyRate(0.1201)).toBe('hard');
    expect(classifyRate(1)).toBe('hard');
  });
});

describe('推荐带 2%–5%', () => {
  it('边界右闭、null 不在带内', () => {
    expect(inComfortBand(0.02)).toBe(true);
    expect(inComfortBand(0.05)).toBe(true);
    expect(inComfortBand(0.0199)).toBe(false);
    expect(inComfortBand(0.0501)).toBe(false);
    expect(inComfortBand(null)).toBe(false);
  });
});

describe('降级上界（srs 不可用）', () => {
  it('所有词元都算生词，rate=1', () => {
    const counts = upperBoundRate([lemma('a', 'w_1'), lemma('b', null), lemma('c', 'w_3')]);
    expect(counts.new_word_count).toBe(3);
    expect(counts.new_word_rate).toBe(1);
    expect(counts.oov_lemma_count).toBe(1);
    expect(counts.unknown_state_lemma_count).toBe(2);
  });
});

describe('排序', () => {
  const base = { level: 'moderate', word_count: 500, new_word_rate: 0.04, in_comfort_band: true };

  it('推荐带内优先', () => {
    const outOfBand = { ...base, article_uid: 'a_000001', new_word_rate: 0.02, in_comfort_band: false };
    const inBand = { ...base, article_uid: 'a_000002' };
    expect([outOfBand, inBand].sort((a, b) => compareRecommended(a, b))[0].article_uid).toBe('a_000002');
  });

  it('同为带内时离 3.5% 更近者先', () => {
    const near = { ...base, article_uid: 'a_000001', new_word_rate: 0.035 };
    const far = { ...base, article_uid: 'a_000002', new_word_rate: 0.05 };
    expect([far, near].sort((a, b) => compareRecommended(a, b))[0].article_uid).toBe('a_000001');
  });

  it('同距离时分级更易先，再按词数少先，最后 uid 升序', () => {
    const easy = { ...base, article_uid: 'a_000009', level: 'easy', new_word_rate: 0.035, word_count: 900 };
    const moderate = { ...base, article_uid: 'a_000001', level: 'moderate', new_word_rate: 0.035, word_count: 100 };
    expect([moderate, easy].sort((a, b) => compareRecommended(a, b))[0].article_uid).toBe('a_000009');

    const big = { ...base, article_uid: 'a_000001', level: 'easy', word_count: 900, new_word_rate: 0.035 };
    const small = { ...base, article_uid: 'a_000002', level: 'easy', word_count: 100, new_word_rate: 0.035 };
    expect([big, small].sort((a, b) => compareRecommended(a, b))[0].article_uid).toBe('a_000002');

    const sameA = { ...base, article_uid: 'a_000001', level: 'easy', word_count: 100, new_word_rate: 0.035 };
    const sameB = { ...base, article_uid: 'a_000002', level: 'easy', word_count: 100, new_word_rate: 0.035 };
    expect([sameB, sameA].sort((a, b) => compareRecommended(a, b))[0].article_uid).toBe('a_000001');
  });

  it('newest 按 created_at 降序，同刻按 uid 降序', () => {
    const rows = [
      { article_uid: 'a_000001', created_at: '2026-12-01T00:00:00.000Z' },
      { article_uid: 'a_000002', created_at: '2026-12-02T00:00:00.000Z' },
      { article_uid: 'a_000003', created_at: '2026-12-02T00:00:00.000Z' },
    ];
    expect(rows.sort(compareNewest).map((row) => row.article_uid)).toEqual(['a_000003', 'a_000002', 'a_000001']);
  });
});
