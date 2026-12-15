import { invalidParam } from '../http/errors.js';

export const FORM_MIN_LENGTH = 1;
export const FORM_MAX_LENGTH = 64;

/** 只折算全角字母与数字；全角标点保持原样（中文文本里的「，」不是词内标点）。 */
const FULLWIDTH_RANGES: Array<readonly [number, number]> = [
  [0xff10, 0xff19],
  [0xff21, 0xff3a],
  [0xff41, 0xff5a],
];
const FULLWIDTH_OFFSET = 0xfee0;
const IDEOGRAPHIC_SPACE = 0x3000;
const NO_BREAK_SPACE = 0x00a0;

const EDGE_PUNCTUATION = new Set(
  [...'.,!?;:"\'()[]{}<>…—–·、，。！？；：（）【】《》「」『』“”'],
);

/** 全角字母/数字 → 半角；表意空格与不换行空格 → 普通空格。标点不动。 */
export function toHalfWidth(input: string): string {
  let out = '';
  for (const char of input) {
    const code = char.codePointAt(0) ?? 0;
    if (code === IDEOGRAPHIC_SPACE || code === NO_BREAK_SPACE) {
      out += ' ';
    } else {
      const wide = FULLWIDTH_RANGES.some(([start, end]) => code >= start && code <= end);
      out += wide ? String.fromCharCode(code - FULLWIDTH_OFFSET) : char;
    }
  }
  return out;
}

/**
 * 归一（设计稿 §2.6）：trim → 全角转半角 → 小写 → 弯撇号转直 → 去首尾标点 → 折叠空白。
 * 只做字符串层面的规整，不做形态学还原（geese→goose 不在本服务职责内）。
 */
export function normalizeForm(raw: string): string {
  let text = toHalfWidth(raw)
    .replace(/[’‘`´]/g, "'")
    .toLowerCase()
    .replace(/\s+/g, ' ')
    .trim();

  let start = 0;
  let end = text.length;
  while (start < end && EDGE_PUNCTUATION.has(text[start] as string)) {
    start += 1;
  }
  while (end > start && EDGE_PUNCTUATION.has(text[end - 1] as string)) {
    end -= 1;
  }
  text = text.slice(start, end);
  return text.replace(/\s+/g, ' ').trim();
}

/** 归一 + 长度校验（1–64）。空串/超长都是 400/10001。 */
export function normalizeQuery(raw: string, field: string): string {
  const normalized = normalizeForm(raw);
  if (normalized.length < FORM_MIN_LENGTH) {
    throw invalidParam(`${field} must not be empty`, { field });
  }
  if (normalized.length > FORM_MAX_LENGTH) {
    throw invalidParam(`${field} must be at most ${FORM_MAX_LENGTH} characters`, { field });
  }
  return normalized;
}

export type CandidateHit = 'lemma' | 'form';

export type NormalizeCandidate = {
  word_id: string;
  lemma: string;
  hit: CandidateHit;
  form_type: string | null;
  freq_band: number | null;
  freq_rank: number | null;
};

const HIGHEST_RANK = Number.MAX_SAFE_INTEGER;

/**
 * 消歧排序（设计稿 §2.6）：freq_rank 升序 NULLS LAST → lemma 命中优先 →
 * freq_band 升序 → word_uid 升序（保证多次调用一致）。
 *
 * 高频先于「自己是词元」：`saw`（过去式，属 see，rank 120）应当压过 `saw`（名词，rank 4100）。
 * 设计稿 §2.6 的原始表格把 lemma 放在第一序，与同节的示例自相矛盾，已按示例修正。
 */
export function compareCandidates(a: NormalizeCandidate, b: NormalizeCandidate): number {
  const rankA = a.freq_rank ?? HIGHEST_RANK;
  const rankB = b.freq_rank ?? HIGHEST_RANK;
  if (rankA !== rankB) {
    return rankA - rankB;
  }
  if (a.hit !== b.hit) {
    return a.hit === 'lemma' ? -1 : 1;
  }
  const bandA = a.freq_band ?? Number.MAX_SAFE_INTEGER;
  const bandB = b.freq_band ?? Number.MAX_SAFE_INTEGER;
  if (bandA !== bandB) {
    return bandA - bandB;
  }
  return a.word_id < b.word_id ? -1 : a.word_id > b.word_id ? 1 : 0;
}

/** 第一名与第二名同为高频（freq_band 相同）才算 ambiguous，其余情况 P0 直接用 best。 */
export function isAmbiguous(candidates: NormalizeCandidate[]): boolean {
  const first = candidates[0];
  const second = candidates[1];
  if (!first || !second) {
    return false;
  }
  return (first.freq_band ?? -1) === (second.freq_band ?? -2);
}
