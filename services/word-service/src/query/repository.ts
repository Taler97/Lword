/**
 * 数据访问接口。路由与拼装只依赖这个接口：
 * 生产实现是 KyselyWordRepository（Kysely builder），单测/契约测试用内存假实现，不需要真库。
 */

export type WordRow = {
  id: string;
  word_uid: string;
  lemma: string;
  entry_type: string;
  phonetic_uk: string | null;
  phonetic_us: string | null;
  audio_url: string | null;
  freq_rank: number | null;
  freq_band: number | null;
  tags: unknown;
  senses: unknown;
  forms: unknown;
  root_id: string | null;
  root_status: string;
  root_segments: unknown;
  updated_at: Date;
};

export type ExampleRow = {
  id: string;
  sense_no: number | null;
  sentence_en: string;
  sentence_zh: string | null;
  source: string | null;
  audio_url: string | null;
  is_pair: boolean;
};

export type RelationRow = {
  related_word_id: string;
  relation_type: string;
  diff_tag: string | null;
  diff_note: string | null;
  weight: number | null;
  confidence: string | null;
  word_uid: string;
  lemma: string;
  phonetic_uk: string | null;
  senses: unknown;
};

export type MorphemeRow = {
  morpheme_uid: string;
  text: string;
  kind: string;
  meaning_zh: string | null;
  origin: string | null;
};

export type CandidateRow = {
  id: string;
  word_uid: string;
  lemma: string;
  freq_rank: number | null;
  freq_band: number | null;
  hit: string;
  form_type: string | null;
};

export type SearchRow = {
  id: string;
  word_uid: string;
  lemma: string;
  entry_type: string;
  phonetic_uk: string | null;
  phonetic_us: string | null;
  senses: unknown;
  freq_rank: number | null;
  freq_band: number | null;
  lvl: number;
};

export type SearchPage = {
  rows: SearchRow[];
  total: number;
};

/** 学习入口 band 池只需要两列；不等于 WordRow，避免多取 senses/forms 等重字段。 */
export type WordBandRow = {
  word_uid: string;
  freq_band: number | null;
};

export interface WordRepository {
  /** readyz 用：SELECT 1 */
  ping(): Promise<void>;
  /** 接受 w_xxxxxxxx 或数字 id；查不到返回 null */
  findWord(ref: string): Promise<WordRow | null>;
  findWordByLemma(lemma: string): Promise<WordRow | null>;
  findWordsByRefs(refs: string[]): Promise<WordRow[]>;
  /** 只读活动词的 word_uid+freq_band；只接受 word_uid，不存在/已删除的词不返回 */
  findWordBands(refs: string[]): Promise<WordBandRow[]>;
  findExamples(wordId: string): Promise<ExampleRow[]>;
  findRelations(wordId: string): Promise<RelationRow[]>;
  findMorpheme(morphemeId: string): Promise<MorphemeRow | null>;
  findCandidates(form: string, limit: number): Promise<CandidateRow[]>;
  search(query: string, limit: number, offset: number): Promise<SearchPage>;
}
