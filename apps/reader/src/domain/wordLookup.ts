/** Lookup wire types and tiny pure helpers shared by the word window and tests. */

export interface LookupWord {
  word_id: string;
  lemma: string;
  phonetic_uk: string | null;
  phonetic_us: string | null;
  pos: string | null;
  gloss_zh: string | null;
}

export interface LookupMatched {
  word_id: string;
  lemma: string;
  hit: 'lemma' | 'form';
  form_type: string | null;
  freq_band: string | null;
  freq_rank: number | null;
  is_lemma: boolean;
}

export interface LookupResult {
  form: string;
  word: LookupWord | null;
  matched: LookupMatched[];
  ambiguous: boolean;
  found: boolean;
}

/** One complete token from body v1, in UTF-16 offsets local to its sentence. */
export interface LookupTarget {
  paragraphIndex: number;
  sentenceIndex: number;
  start: number;
  end: number;
  text: string;
}

export interface NotebookPage {
  items: { word_id: string; source: string; added_at: string }[];
  page: number;
  page_size: number;
  total: number;
}

export interface NotebookAddResult {
  added: string[];
  failed: { word_id: string; code: number; message: string }[];
  total: number;
  succeeded: number;
}

const FORM_TYPE_LABELS: Record<string, string> = {
  past: '过去式',
  past_participle: '过去分词',
  present_participle: '现在分词',
  ing: '现在分词',
  third_person_singular: '第三人称单数',
  '3sg': '第三人称单数',
  comparative: '比较级',
  superlative: '最高级',
  plural: '复数',
};

export function formTypeLabel(formType: string | null | undefined): string | null {
  if (!formType) return null;
  return FORM_TYPE_LABELS[formType] ?? formType;
}

/** The lookup response has no per-candidate detail; keep every candidate and the selected form's labels. */
export function formTypeLabelsForWord(matched: LookupMatched[], wordId: string): string[] {
  const labels: string[] = [];
  for (const candidate of matched) {
    if (candidate.word_id !== wordId) continue;
    const label = formTypeLabel(candidate.form_type);
    if (label && !labels.includes(label)) labels.push(label);
  }
  return labels;
}

export function lookupForm(text: string): string | null {
  const form = text.trim();
  if (form.length < 1 || form.length > 64) return null;
  return form;
}

export function lookupTarget(
  paragraphIndex: number,
  sentenceIndex: number,
  token: { text: string; start: number; end: number },
): LookupTarget | null {
  if (!lookupForm(token.text)) return null;
  if (!Number.isInteger(token.start) || !Number.isInteger(token.end) || token.start < 0 || token.end <= token.start) {
    return null;
  }
  return {
    paragraphIndex,
    sentenceIndex,
    start: token.start,
    end: token.end,
    text: token.text,
  };
}

/** Offset is the UTF-16 caret position within a sentence text node. */
export function tokenAtOffset(
  tokens: { text: string; start: number; end: number }[],
  offset: number,
) {
  return tokens.find((token) => offset >= token.start && offset < token.end) ?? null;
}

export function tokenEndingAtOffset(
  tokens: { text: string; start: number; end: number }[],
  offset: number,
) {
  return tokens.find((token) => offset === token.end) ?? null;
}

export function isSameLookupTarget(a: LookupTarget, b: LookupTarget): boolean {
  return (
    a.paragraphIndex === b.paragraphIndex &&
    a.sentenceIndex === b.sentenceIndex &&
    a.start === b.start &&
    a.end === b.end &&
    a.text === b.text
  );
}

export function isWordInNotebookPage(page: NotebookPage, wordId: string): boolean {
  return page.items.some((item) => item.word_id === wordId);
}
