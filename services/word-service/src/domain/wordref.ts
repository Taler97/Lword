import type { Sense } from './senses.js';

/** 02 §1 的 WordRef：卡片列表/批量/搜索共用。 */
export type WordRef = {
  word_id: string;
  lemma: string;
  phonetic_uk: string | null;
  phonetic_us: string | null;
  pos: string | null;
  gloss_zh: string | null;
};

/**
 * pos / gloss_zh 由 senses[0]（已按 no 升序）派生：
 * words 表没有 pos / gloss_zh 列（v2 决策，见 docs/historyDesign/14 §5），不能另外存一份。
 * senses 为空时返回 null，不打 500。
 */
export function deriveWordRef(input: {
  word_uid: string;
  lemma: string;
  phonetic_uk: string | null;
  phonetic_us: string | null;
  senses: Sense[];
}): WordRef {
  const first = input.senses[0];
  return {
    word_id: input.word_uid,
    lemma: input.lemma,
    phonetic_uk: input.phonetic_uk,
    phonetic_us: input.phonetic_us,
    pos: first?.pos ?? null,
    gloss_zh: first?.zh ?? null,
  };
}
