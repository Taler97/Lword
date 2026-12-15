import type { LemmaFact } from './body.js';

/** srs 状态视图：key = word_uid，value = 最近一次复习结果。 */
export type StateEntry = {
  last_result: 'again' | 'hard' | 'good' | 'easy' | null;
};

export type StatesView = Map<string, StateEntry>;

export type RateCounts = {
  distinct_lemma_count: number;
  new_word_count: number;
  /** 空文章（无词元）时是 null，不是 0（设计稿黄金用例 #9）。 */
  new_word_rate: number | null;
  oov_lemma_count: number;
  unknown_state_lemma_count: number;
  failed_lemma_count: number;
};

export type Readability = 'easy' | 'moderate' | 'challenging' | 'hard';

/** PRD §4.3 分级（边界右闭）；空文章返回 null。 */
export function classifyRate(rate: number | null): Readability | null {
  if (rate === null) {
    return null;
  }
  if (rate <= 0.03) {
    return 'easy';
  }
  if (rate <= 0.07) {
    return 'moderate';
  }
  if (rate <= 0.12) {
    return 'challenging';
  }
  return 'hard';
}

/** PRD §4.1 推荐带（待 B-3 拍板，改区间只改这两个常量）。 */
export const RECOMMEND_BAND = { min: 0.02, max: 0.05 } as const;

export function inComfortBand(rate: number | null): boolean {
  if (rate === null) {
    return false;
  }
  return rate >= RECOMMEND_BAND.min && rate <= RECOMMEND_BAND.max;
}

function round4(value: number): number {
  return Math.round(value * 10_000) / 10_000;
}

/**
 * 生词率唯一实现点（设计稿 §2.11）。
 *
 * is_new(lemma) = OOV（无 uid） ∪ srs 无状态 ∪ `last_result='again'`
 * rate = |{lemma : is_new}| / |distinct|，分母含 OOV。
 */
export function computeRate(lemmas: LemmaFact[], states: StatesView): RateCounts {
  const distinct = lemmas.length;
  let oov = 0;
  let unknown = 0;
  let failed = 0;

  for (const fact of lemmas) {
    if (fact.wordUid === null) {
      oov += 1;
      continue;
    }
    const state = states.get(fact.wordUid);
    if (!state) {
      unknown += 1;
      continue;
    }
    if (state.last_result === 'again') {
      failed += 1;
    }
  }

  const newWordCount = oov + unknown + failed;
  return {
    distinct_lemma_count: distinct,
    new_word_count: newWordCount,
    new_word_rate: distinct === 0 ? null : round4(newWordCount / distinct),
    oov_lemma_count: oov,
    unknown_state_lemma_count: unknown,
    failed_lemma_count: failed,
  };
}

/** srs 不可用时的上界：所有词元都按生词算（设计稿 §2.14）。 */
export function upperBoundRate(lemmas: LemmaFact[]): RateCounts {
  const distinct = lemmas.length;
  return {
    distinct_lemma_count: distinct,
    new_word_count: distinct,
    new_word_rate: distinct === 0 ? null : 1,
    oov_lemma_count: lemmas.filter((fact) => fact.wordUid === null).length,
    unknown_state_lemma_count: lemmas.filter((fact) => fact.wordUid !== null).length,
    failed_lemma_count: 0,
  };
}

const LEVEL_WEIGHT: Record<string, number> = { easy: 0, moderate: 1, challenging: 2, hard: 3 };

export type Rankable = {
  article_uid: string;
  level: string;
  word_count: number;
  new_word_rate: number | null;
  in_comfort_band: boolean;
};

/**
 * 推荐排序（设计稿 §2.4）：
 * 推荐带内优先 → 离 3.5% 越近越靠前 → 分级越易越靠前 → 词数越少越靠前 → uid 稳定排序。
 */
export function compareRecommended(a: Rankable, b: Rankable): number {
  if (a.in_comfort_band !== b.in_comfort_band) {
    return a.in_comfort_band ? -1 : 1;
  }
  const distance = Math.abs((a.new_word_rate ?? 1) - 0.035) - Math.abs((b.new_word_rate ?? 1) - 0.035);
  if (distance !== 0) {
    return distance;
  }
  const level = (LEVEL_WEIGHT[a.level] ?? 9) - (LEVEL_WEIGHT[b.level] ?? 9);
  if (level !== 0) {
    return level;
  }
  if (a.word_count !== b.word_count) {
    return a.word_count - b.word_count;
  }
  return a.article_uid < b.article_uid ? -1 : a.article_uid > b.article_uid ? 1 : 0;
}

export function compareNewest(a: { created_at: string; article_uid: string }, b: { created_at: string; article_uid: string }): number {
  if (a.created_at !== b.created_at) {
    return a.created_at < b.created_at ? 1 : -1;
  }
  return a.article_uid < b.article_uid ? 1 : -1;
}
