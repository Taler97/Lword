import type {
  CandidateRow,
  ExampleRow,
  MorphemeRow,
  RelationRow,
  SearchPage,
  SearchRow,
  WordBandRow,
  WordRepository,
  WordRow,
} from '../../src/query/repository.js';

const UPDATED_AT = new Date('2026-12-14T09:00:00.000Z');

function word(partial: Partial<WordRow> & Pick<WordRow, 'id' | 'word_uid' | 'lemma'>): WordRow {
  return {
    entry_type: 'word',
    phonetic_uk: null,
    phonetic_us: null,
    audio_url: null,
    freq_rank: null,
    freq_band: null,
    tags: [],
    senses: [],
    forms: [],
    root_id: null,
    root_status: 'pending',
    root_segments: null,
    updated_at: UPDATED_AT,
    ...partial,
  };
}

/** 真实库抽样：record（四表齐全）、chronicle/recorder（关系）、see/saw（归一歧义）、leave/left（同频歧义）。 */
export const FIXTURE_WORDS: WordRow[] = [
  word({
    id: '42',
    word_uid: 'w_00000042',
    lemma: 'record',
    phonetic_uk: '/ˈrekɔːd/',
    freq_rank: 812,
    freq_band: 1,
    tags: ['cet4', 'gk'],
    senses: [
      { no: 1, kind: 'sense', pos: 'n.', pos_source: 'explicit', zh: '记录；档案', en: 'a written account' },
      { no: 2, kind: 'sense', pos: 'v.', pos_source: 'explicit', zh: '记录；录音' },
    ],
    forms: [
      { form: 'record', lemma: true },
      { form: 'records', type: 'plural' },
      { form: 'recorded', type: 'past' },
    ],
    root_id: '123',
    root_status: 'done',
    root_segments: ['re', 'cord'],
  }),
  word({
    id: '91',
    word_uid: 'w_00000091',
    lemma: 'chronicle',
    phonetic_uk: '/ˈkrɒnɪkl/',
    freq_rank: 2100,
    freq_band: 2,
    senses: [{ no: 1, pos: 'n.', zh: '编年史' }],
  }),
  word({
    id: '401',
    word_uid: 'w_00000401',
    lemma: 'recorder',
    freq_rank: 3000,
    freq_band: 2,
    senses: [{ no: 1, pos: 'n.', zh: '录音机' }],
  }),
  word({
    id: '1234',
    word_uid: 'w_00001234',
    lemma: 'see',
    freq_rank: 120,
    freq_band: 1,
    senses: [{ no: 1, pos: 'v.', zh: '看见' }],
    forms: [
      { form: 'see', lemma: true },
      { form: 'saw', type: 'past' },
      { form: 'seen', type: 'past' },
    ],
  }),
  word({
    id: '5678',
    word_uid: 'w_00005678',
    lemma: 'saw',
    freq_rank: 4100,
    freq_band: 2,
    senses: [{ no: 1, pos: 'n.', zh: '锯子' }],
    forms: [{ form: 'saw', lemma: true }],
  }),
  word({
    id: '777',
    word_uid: 'w_00000777',
    lemma: 'leave',
    freq_rank: 300,
    freq_band: 1,
    senses: [{ no: 1, pos: 'v.', zh: '离开' }],
    forms: [
      { form: 'leave', lemma: true },
      { form: 'left', type: 'past' },
    ],
  }),
  word({
    id: '778',
    word_uid: 'w_00000778',
    lemma: 'left',
    freq_rank: 400,
    freq_band: 1,
    senses: [{ no: 1, pos: 'adj.', zh: '左边的' }],
    forms: [{ form: 'left', lemma: true }],
  }),
];

export const FIXTURE_EXAMPLES: Array<ExampleRow & { word_id: string }> = [
  {
    word_id: '42',
    id: '9001',
    sense_no: 1,
    sentence_en: 'He keeps a record of every sale.',
    sentence_zh: '他把每笔销售都记录下来。',
    source: 'wordnet',
    audio_url: null,
    is_pair: false,
  },
  {
    word_id: '42',
    id: '9100',
    sense_no: null,
    sentence_en: 'Records show the trend clearly.',
    sentence_zh: '记录清楚地显示了趋势。',
    source: 'tatoeba',
    audio_url: null,
    is_pair: false,
  },
  {
    word_id: '42',
    id: '9002',
    sense_no: 1,
    sentence_en: 'The record was broken again.',
    sentence_zh: null,
    source: 'wordnet',
    audio_url: null,
    is_pair: false,
  },
];

type RelationFixture = {
  word_id: string;
  related_word_id: string;
  relation_type: string;
  diff_tag: string | null;
  diff_note: string | null;
  weight: number | null;
  confidence: string | null;
};

export const FIXTURE_RELATIONS: RelationFixture[] = [
  {
    word_id: '42',
    related_word_id: '91',
    relation_type: 'synonym',
    diff_tag: '语域',
    diff_note: '更书面',
    weight: 80,
    confidence: '0.91',
  },
  {
    word_id: '42',
    related_word_id: '401',
    relation_type: 'lookalike',
    diff_tag: '词形',
    diff_note: null,
    weight: 60,
    confidence: null,
  },
];

export const FIXTURE_MORPHEMES: MorphemeRow[] = [
  { morpheme_uid: 'm_000123', text: 'cord', kind: 'root', meaning_zh: '心', origin: 'latin' },
];

function formIndexOf(row: WordRow): string[] {
  const forms = Array.isArray(row.forms) ? (row.forms as Array<{ form?: unknown; norm?: unknown }>) : [];
  return forms
    .map((item) => (typeof item.norm === 'string' ? item.norm : typeof item.form === 'string' ? item.form.toLowerCase() : null))
    .filter((item): item is string => item !== null);
}

function formTypeOf(row: WordRow, form: string): string | null {
  const forms = Array.isArray(row.forms) ? (row.forms as Array<{ form?: unknown; norm?: unknown; type?: unknown }>) : [];
  for (const item of forms) {
    const name = typeof item.norm === 'string' ? item.norm : typeof item.form === 'string' ? item.form.toLowerCase() : null;
    if (name === form) {
      return typeof item.type === 'string' ? item.type : null;
    }
  }
  return null;
}

/**
 * 内存假实现：语义对齐 KyselyWordRepository 的查询结果（含 lookalike 反方向、按 id 去重），
 * 让契约测试不需要数据库。
 */
export class FakeWordRepository implements WordRepository {
  constructor(
    private readonly words: WordRow[] = FIXTURE_WORDS,
    private readonly examples: typeof FIXTURE_EXAMPLES = FIXTURE_EXAMPLES,
    private readonly relations: RelationFixture[] = FIXTURE_RELATIONS,
    private readonly morphemes: MorphemeRow[] = FIXTURE_MORPHEMES,
  ) {}

  async ping(): Promise<void> {
    return;
  }

  async findWord(ref: string): Promise<WordRow | null> {
    return this.words.find((row) => row.word_uid === ref || row.id === ref) ?? null;
  }

  async findWordByLemma(lemma: string): Promise<WordRow | null> {
    const lowered = lemma.toLowerCase();
    return this.words.find((row) => row.lemma.toLowerCase() === lowered) ?? null;
  }

  async findWordsByRefs(refs: string[]): Promise<WordRow[]> {
    return this.words.filter((row) => refs.includes(row.word_uid) || refs.includes(row.id));
  }

  async findWordBands(refs: string[]): Promise<WordBandRow[]> {
    const wanted = new Set(refs);
    return this.words
      .filter((row) => wanted.has(row.word_uid))
      .map(({ word_uid, freq_band }) => ({ word_uid, freq_band }));
  }

  async findExamples(wordId: string): Promise<ExampleRow[]> {
    return this.examples
      .filter((row) => row.word_id === wordId)
      .map(({ word_id: _wordId, ...rest }) => rest)
      .sort((a, b) => {
        const senseA = a.sense_no ?? Number.MAX_SAFE_INTEGER;
        const senseB = b.sense_no ?? Number.MAX_SAFE_INTEGER;
        return senseA - senseB || Number(a.id) - Number(b.id);
      });
  }

  async findRelations(wordId: string): Promise<RelationRow[]> {
    const rows: RelationRow[] = [];
    for (const relation of this.relations) {
      // 正方向：所有类型；反方向：lookalike / synonym / antonym（与 SQL 一致）
      const forward = relation.word_id === wordId;
      const backward =
        (relation.relation_type === 'lookalike' ||
          relation.relation_type === 'synonym' ||
          relation.relation_type === 'antonym') &&
        relation.related_word_id === wordId;
      if (!forward && !backward) {
        continue;
      }
      const otherRef = forward ? relation.related_word_id : relation.word_id;
      const other = this.words.find((row) => row.id === otherRef);
      if (!other) {
        continue;
      }
      rows.push({
        related_word_id: other.id,
        relation_type: relation.relation_type,
        diff_tag: relation.diff_tag,
        diff_note: relation.diff_note,
        weight: relation.weight,
        confidence: relation.confidence,
        word_uid: other.word_uid,
        lemma: other.lemma,
        phonetic_uk: other.phonetic_uk,
        senses: other.senses,
      });
    }
    return rows;
  }

  async findMorpheme(morphemeId: string): Promise<MorphemeRow | null> {
    const target = this.words.find((row) => row.root_id === morphemeId);
    if (!target) {
      return null;
    }
    return this.morphemes[0] ?? null;
  }

  async findCandidates(form: string, limit: number): Promise<CandidateRow[]> {
    const rows: CandidateRow[] = [];
    for (const row of this.words) {
      const isLemma = row.lemma.toLowerCase() === form;
      const matchesForm = formIndexOf(row).includes(form);
      if (!isLemma && !matchesForm) {
        continue;
      }
      rows.push({
        id: row.id,
        word_uid: row.word_uid,
        lemma: row.lemma,
        freq_rank: row.freq_rank,
        freq_band: row.freq_band,
        hit: isLemma ? 'lemma' : 'form',
        form_type: isLemma ? 'lemma' : formTypeOf(row, form),
      });
      if (rows.length >= limit) {
        break;
      }
    }
    return rows;
  }

  async search(query: string, limit: number, offset: number): Promise<SearchPage> {
    const matches: Array<SearchRow & { order: number }> = [];
    for (const row of this.words) {
      let lvl: number | null = null;
      if (row.lemma.toLowerCase() === query) {
        lvl = 0;
      } else if (row.lemma.toLowerCase().startsWith(query)) {
        lvl = 1;
      } else if (formIndexOf(row).includes(query)) {
        lvl = 2;
      }
      if (lvl === null) {
        continue;
      }
      matches.push({
        id: row.id,
        word_uid: row.word_uid,
        lemma: row.lemma,
        entry_type: row.entry_type,
        phonetic_uk: row.phonetic_uk,
        phonetic_us: row.phonetic_us,
        senses: row.senses,
        freq_rank: row.freq_rank,
        freq_band: row.freq_band,
        lvl,
        order: 0,
      });
    }
    matches.sort(
      (a, b) =>
        a.lvl - b.lvl ||
        (a.freq_rank ?? Number.MAX_SAFE_INTEGER) - (b.freq_rank ?? Number.MAX_SAFE_INTEGER) ||
        (a.word_uid < b.word_uid ? -1 : a.word_uid > b.word_uid ? 1 : 0),
    );
    const page = matches.slice(offset, offset + limit).map(({ order: _order, ...rest }) => rest);
    return { rows: page, total: matches.length };
  }
}
