import type { GrammarItem, GrammarLabel, GrammarLayer } from '../types';

export const MIN_GRAMMAR_TEXT_LENGTH = 1;
export const MAX_GRAMMAR_TEXT_LENGTH = 2000;

export const GRAMMAR_COMPONENT_TAGS = ['主语', '谓语', '宾语', '定语', '状语', '补语', '表语', '系动词'] as const;
export const GRAMMAR_CLAUSE_TAGS = [
  '主语从句',
  '宾语从句',
  '表语从句',
  '同位语从句',
  '定语从句',
  '状语从句',
] as const;

export function grammarTagKind(tag: string): 'clause' | 'component' | 'other' {
  if ((GRAMMAR_CLAUSE_TAGS as readonly string[]).includes(tag)) return 'clause';
  if ((GRAMMAR_COMPONENT_TAGS as readonly string[]).includes(tag)) return 'component';
  return 'other';
}

/** Client-side guard; the server still owns authoritative validation. */
export function validateGrammarTextLength(text: string): string | null {
  const length = text.length;
  if (length < MIN_GRAMMAR_TEXT_LENGTH) {
    return '选中文本为空，请重新选择一整句或一整段。';
  }
  if (length > MAX_GRAMMAR_TEXT_LENGTH) {
    return `选中文本过长（${length}/${MAX_GRAMMAR_TEXT_LENGTH} 字符），请选择较短的一整句或一整段。`;
  }
  return null;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object';
}

function normalizeLabel(value: unknown): GrammarLabel | null {
  if (!isRecord(value)) return null;
  if (
    typeof value.tag !== 'string' ||
    typeof value.start !== 'number' ||
    typeof value.end !== 'number'
  ) {
    return null;
  }
  return { tag: value.tag, start: value.start, end: value.end };
}

function normalizeItem(value: unknown): GrammarItem | null {
  if (!isRecord(value)) return null;
  if (typeof value.item_id !== 'string' || !isRecord(value.anchor)) return null;
  const labels = Array.isArray(value.labels)
    ? value.labels.map(normalizeLabel).filter((label): label is GrammarLabel => label !== null)
    : [];
  return {
    ...(value as Partial<GrammarItem>),
    item_id: value.item_id,
    anchor: value.anchor as unknown as GrammarItem['anchor'],
    text_hash: typeof value.text_hash === 'string' ? value.text_hash : '',
    parser_version: typeof value.parser_version === 'string' ? value.parser_version : '',
    translation_zh: typeof value.translation_zh === 'string' ? value.translation_zh : '',
    labels,
  };
}

/** Keep server-owned extras intact; defensively fill layer/item arrays. */
export function normalizeGrammarLayer(value: unknown): GrammarLayer {
  const raw = isRecord(value) ? value : {};
  const items = Array.isArray(raw.items)
    ? raw.items.map(normalizeItem).filter((item): item is GrammarItem => item !== null)
    : [];
  return {
    ...raw,
    version: 1,
    parser_version: typeof raw.parser_version === 'string' ? raw.parser_version : '',
    items,
    stale_item_count:
      typeof raw.stale_item_count === 'number' && raw.stale_item_count > 0
        ? raw.stale_item_count
        : 0,
  };
}
