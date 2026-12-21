import { createHash } from 'node:crypto';
import { parseBody } from './body.js';

export const MAX_GRAMMAR_TEXT_LENGTH = 2000;
export const MAX_GRAMMAR_STRUCTURE_ITEMS = 200;

/** 封闭词表：具体成分 / 从句名，不接受泛化「从句」「短语」。 */
export const GRAMMAR_TAGS = [
  '主语',
  '谓语',
  '宾语',
  '定语',
  '状语',
  '补语',
  '表语',
  '系动词',
  '主语从句',
  '宾语从句',
  '表语从句',
  '同位语从句',
  '定语从句',
  '状语从句',
] as const;

export type GrammarTag = (typeof GRAMMAR_TAGS)[number];
const TAG_SET: ReadonlySet<string> = new Set(GRAMMAR_TAGS);

export const GRAMMAR_LOGIC_TAGS = [
  '原因',
  '时间',
  '条件',
  '让步',
  '目的',
  '结果',
  '方式',
  '比较',
  '地点',
] as const;

export type GrammarLogic = (typeof GRAMMAR_LOGIC_TAGS)[number];
const LOGIC_SET: ReadonlySet<string> = new Set(GRAMMAR_LOGIC_TAGS);

export type GrammarPosition = { para_idx: number; sentence_idx: number; offset: number };
export type GrammarAnchor = { start: GrammarPosition; end: GrammarPosition };
export type GrammarSpan = { start: number; end: number };
export type GrammarModifier = GrammarSpan & {
  tag: GrammarTag;
  logic?: GrammarLogic;
  attach_to: GrammarSpan;
};
export type GrammarStructure = {
  trunk: GrammarSpan[];
  predicates: GrammarSpan[];
  modifiers: GrammarModifier[];
};
export type GrammarResult = { translation_zh: string; structure: GrammarStructure };

/** 用户 L2 行中参与校验 / 返回的部分；数据库行还带时间等审计字段。 */
export type GrammarStoredItem = {
  item_id: string;
  anchor: unknown;
  text_hash: string;
  parser_version: string;
  result_json: unknown;
};

export type GrammarLayerItem = {
  item_id: string;
  anchor: GrammarAnchor;
  text_hash: string;
  parser_version: string;
  translation_zh: string;
  structure: GrammarStructure;
};

export type GrammarLayer = {
  version: 1;
  parser_version: string;
  items: GrammarLayerItem[];
  stale_item_count: number;
};

export type GrammarWordToken = { start: number; end: number; text: string };

/** 英文词元扫描；校验器的边界检查与 Qwen 提示使用同一套 UTF-16 下标。 */
export function scanGrammarWordTokens(text: string): GrammarWordToken[] {
  return Array.from(text.matchAll(/[A-Za-z]+(?:['’][A-Za-z]+)*/g), (match) => {
    const start = match.index ?? 0;
    return { start, end: start + match[0].length, text: match[0] };
  });
}

/** 可用的区间端点：词元起止位置的去重升序列表。 */
export function grammarBoundaryOffsets(tokens: readonly GrammarWordToken[]): number[] {
  const offsets = new Set<number>();
  for (const token of tokens) {
    offsets.add(token.start);
    offsets.add(token.end);
  }
  return [...offsets].sort((a, b) => a - b);
}

export type GrammarValidationReason = 'anchor' | 'input_limit' | 'output';

export class GrammarValidationError extends Error {
  constructor(
    readonly reason: GrammarValidationReason,
    message: string,
  ) {
    super(message);
    this.name = 'GrammarValidationError';
  }
}

export function sha256Hex(text: string): string {
  return createHash('sha256').update(text, 'utf8').digest('hex');
}

export function comparePosition(a: GrammarPosition, b: GrammarPosition): number {
  return a.para_idx - b.para_idx || a.sentence_idx - b.sentence_idx || a.offset - b.offset;
}

/** 规范化六元组 → SHA-256；只用于唯一约束 / 快速比较，不对外返回。 */
export function anchorHash(anchor: GrammarAnchor): string {
  return sha256Hex(
    JSON.stringify([
      anchor.start.para_idx,
      anchor.start.sentence_idx,
      anchor.start.offset,
      anchor.end.para_idx,
      anchor.end.sentence_idx,
      anchor.end.offset,
    ]),
  );
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return false;
  }
  const proto = Object.getPrototypeOf(value);
  return proto === Object.prototype || proto === null;
}

function exactKeys(value: Record<string, unknown>, keys: readonly string[]): boolean {
  const actual = Object.keys(value);
  return actual.length === keys.length && keys.every((key) => Object.prototype.hasOwnProperty.call(value, key));
}

function parsePosition(value: unknown): GrammarPosition | null {
  if (!isPlainObject(value) || !exactKeys(value, ['para_idx', 'sentence_idx', 'offset'])) {
    return null;
  }
  const { para_idx, sentence_idx, offset } = value;
  if (![para_idx, sentence_idx, offset].every((part) => Number.isSafeInteger(part) && (part as number) >= 0)) {
    return null;
  }
  return { para_idx: para_idx as number, sentence_idx: sentence_idx as number, offset: offset as number };
}

/** 只解析规范化 anchor 结构（不访问正文）；DB 里坏 anchor 返回 null。 */
export function parseGrammarAnchor(value: unknown): GrammarAnchor | null {
  if (!isPlainObject(value) || !exactKeys(value, ['start', 'end'])) {
    return null;
  }
  const start = parsePosition(value.start);
  const end = parsePosition(value.end);
  if (!start || !end || comparePosition(start, end) >= 0) {
    return null;
  }
  return { start, end };
}

export type AnchorResolution =
  | { ok: true; anchor: GrammarAnchor; text: string }
  | { ok: false; message: string };

/**
 * 纯函数：先验证位置 / 长度 / 形状，再从当前 body 逐句取文本（不 trim、不补空格）。
 * 当前只接受整句或整段；任意连续两句 / 跨段都按 anchor 非法处理。
 */
export function resolveAnchor(bodyInput: unknown, anchorInput: unknown): AnchorResolution {
  if (!isPlainObject(anchorInput) || !exactKeys(anchorInput, ['start', 'end'])) {
    return { ok: false, message: 'anchor must have exactly start and end' };
  }
  const start = parsePosition(anchorInput.start);
  const end = parsePosition(anchorInput.end);
  if (!start || !end) {
    return { ok: false, message: 'anchor positions must contain non-negative integer para_idx, sentence_idx and offset' };
  }
  if (comparePosition(start, end) >= 0) {
    return { ok: false, message: 'anchor start must be before end' };
  }
  const body = parseBody(bodyInput);
  if (start.para_idx !== end.para_idx) {
    return { ok: false, message: 'grammar anchor cannot span paragraphs' };
  }
  const paragraph = body.paragraphs[start.para_idx];
  if (!paragraph) {
    return { ok: false, message: 'anchor paragraph out of range' };
  }
  const startSentence = paragraph.sentences[start.sentence_idx];
  const endSentence = paragraph.sentences[end.sentence_idx];
  if (!startSentence || !endSentence) {
    return { ok: false, message: 'anchor sentence out of range' };
  }
  if (start.offset > startSentence.text.length || end.offset > endSentence.text.length) {
    return { ok: false, message: 'anchor offset out of range' };
  }

  const sameSentence = start.sentence_idx === end.sentence_idx;
  const wholeSentence = start.offset === 0 && end.offset === endSentence.text.length;
  const lastSentence = paragraph.sentences.length - 1;
  const wholeParagraph =
    start.sentence_idx === 0 &&
    start.offset === 0 &&
    end.sentence_idx === lastSentence &&
    end.offset === endSentence.text.length;

  if (sameSentence) {
    if (!wholeSentence) {
      return { ok: false, message: 'grammar only accepts a whole sentence or a whole paragraph' };
    }
  } else if (!wholeParagraph) {
    return { ok: false, message: 'grammar only accepts a whole sentence or a whole paragraph' };
  }

  let text = '';
  if (sameSentence) {
    text = startSentence.text.slice(start.offset, end.offset);
  } else {
    text += startSentence.text.slice(start.offset);
    for (let index = start.sentence_idx + 1; index < end.sentence_idx; index += 1) {
      text += paragraph.sentences[index].text;
    }
    text += endSentence.text.slice(0, end.offset);
  }
  if (text.length === 0) {
    return { ok: false, message: 'anchor selects empty text' };
  }
  return {
    ok: true,
    anchor: { start: { ...start }, end: { ...end } },
    text,
  };
}

export function validateAnchor(body: unknown, anchor: unknown): { anchor: GrammarAnchor; text: string } {
  const resolved = resolveAnchor(body, anchor);
  if (!resolved.ok) {
    throw new GrammarValidationError('anchor', resolved.message);
  }
  return { anchor: resolved.anchor, text: resolved.text };
}

export function assertTextLength(text: string): void {
  if (text.length > MAX_GRAMMAR_TEXT_LENGTH) {
    throw new GrammarValidationError(
      'input_limit',
      `grammar text exceeds ${MAX_GRAMMAR_TEXT_LENGTH} UTF-16 code units`,
    );
  }
}

/**
 * 校验 grammar-v3 结构：三段非连续主干、谓语、显式挂载点的修饰。
 * 这是纯函数；通过后才按阅读顺序规范化数组并 trim 翻译。
 */
export function validateGeneratedResult(value: unknown, text: string): GrammarResult {
  if (!isPlainObject(value) || !exactKeys(value, ['translation_zh', 'structure'])) {
    throw new GrammarValidationError('output', 'grammar output must contain exactly translation_zh and structure');
  }
  if (typeof value.translation_zh !== 'string' || value.translation_zh.trim().length === 0) {
    throw new GrammarValidationError('output', 'translation_zh must be a non-empty string');
  }
  if (!isPlainObject(value.structure) || !exactKeys(value.structure, ['trunk', 'predicates', 'modifiers'])) {
    throw new GrammarValidationError(
      'output',
      'structure must contain exactly trunk, predicates and modifiers',
    );
  }
  const rawStructure = value.structure;
  if (
    !Array.isArray(rawStructure.trunk) ||
    !Array.isArray(rawStructure.predicates) ||
    !Array.isArray(rawStructure.modifiers)
  ) {
    throw new GrammarValidationError('output', 'structure trunk, predicates and modifiers must be arrays');
  }
  const totalItems =
    rawStructure.trunk.length + rawStructure.predicates.length + rawStructure.modifiers.length;
  if (totalItems > MAX_GRAMMAR_STRUCTURE_ITEMS) {
    throw new GrammarValidationError(
      'output',
      `grammar structure exceeds ${MAX_GRAMMAR_STRUCTURE_ITEMS} items in total`,
    );
  }

  const wordTokens = scanGrammarWordTokens(text);
  const wordStarts = new Set(wordTokens.map((token) => token.start));
  const wordEnds = new Set(wordTokens.map((token) => token.end));
  const cutsSurrogate = (boundary: number): boolean => {
    const before = text.charCodeAt(boundary - 1);
    const after = text.charCodeAt(boundary);
    return before >= 0xd800 && before <= 0xdbff && after >= 0xdc00 && after <= 0xdfff;
  };
  const readSpan = (raw: unknown, path: string): GrammarSpan => {
    if (!isPlainObject(raw) || !exactKeys(raw, ['start', 'end'])) {
      throw new GrammarValidationError('output', `${path} must contain exactly start and end`);
    }
    if (!Number.isSafeInteger(raw.start) || !Number.isSafeInteger(raw.end)) {
      throw new GrammarValidationError('output', `${path} start/end must be integers`);
    }
    const start = raw.start as number;
    const end = raw.end as number;
    if (start < 0 || end > text.length || start >= end) {
      throw new GrammarValidationError('output', `${path} range is outside the selected text`);
    }
    const slice = text.slice(start, end);
    if (slice.length === 0 || slice.trim().length === 0) {
      throw new GrammarValidationError('output', `${path} must cover non-whitespace text`);
    }
    if (slice !== slice.trim()) {
      throw new GrammarValidationError('output', `${path} must not have leading or trailing whitespace`);
    }
    if (cutsSurrogate(start) || cutsSurrogate(end)) {
      throw new GrammarValidationError('output', `${path} boundary splits a UTF-16 surrogate pair`);
    }
    if (!wordStarts.has(start) || !wordEnds.has(end)) {
      throw new GrammarValidationError(
        'output',
        `${path} start/end must align with whole English word-token boundaries`,
      );
    }
    return { start, end };
  };
  const overlapsSpan = (a: GrammarSpan, b: GrammarSpan): boolean => a.start < b.end && b.start < a.end;
  const containsSpan = (outer: GrammarSpan, inner: GrammarSpan): boolean =>
    outer.start <= inner.start && inner.end <= outer.end;

  const trunk = rawStructure.trunk.map((raw, index) => readSpan(raw, `structure.trunk[${index}]`));
  if (trunk.length === 0) {
    throw new GrammarValidationError('output', 'structure.trunk must contain at least one span');
  }
  for (let i = 0; i < trunk.length; i += 1) {
    for (let j = i + 1; j < trunk.length; j += 1) {
      if (overlapsSpan(trunk[i], trunk[j])) {
        throw new GrammarValidationError('output', 'structure.trunk spans must not overlap');
      }
    }
  }

  const predicates = rawStructure.predicates.map((raw, index) =>
    readSpan(raw, `structure.predicates[${index}]`),
  );
  if (predicates.length === 0) {
    throw new GrammarValidationError('output', 'structure.predicates must contain at least one span');
  }
  for (let i = 0; i < predicates.length; i += 1) {
    for (let j = i + 1; j < predicates.length; j += 1) {
      if (overlapsSpan(predicates[i], predicates[j])) {
        throw new GrammarValidationError('output', 'structure.predicates spans must not overlap');
      }
    }
  }

  const modifiers: GrammarModifier[] = [];
  for (let index = 0; index < rawStructure.modifiers.length; index += 1) {
    const path = `structure.modifiers[${index}]`;
    const raw = rawStructure.modifiers[index];
    if (!isPlainObject(raw)) {
      throw new GrammarValidationError('output', `${path} must be an object`);
    }
    const hasLogic = Object.prototype.hasOwnProperty.call(raw, 'logic');
    const allowedKeys = hasLogic
      ? ['start', 'end', 'tag', 'logic', 'attach_to']
      : ['start', 'end', 'tag', 'attach_to'];
    if (!exactKeys(raw, allowedKeys)) {
      throw new GrammarValidationError(
        'output',
        `${path} must contain start, end, tag, attach_to and optional logic only`,
      );
    }
    if (typeof raw.tag !== 'string' || !TAG_SET.has(raw.tag)) {
      throw new GrammarValidationError('output', 'modifier tag is not in the closed grammar vocabulary');
    }
    const tag = raw.tag as GrammarTag;
    if (hasLogic && tag !== '状语从句') {
      throw new GrammarValidationError('output', 'modifier logic is only allowed on 状语从句');
    }
    let logic: GrammarLogic | undefined;
    if (hasLogic && raw.logic !== null) {
      if (typeof raw.logic !== 'string' || !LOGIC_SET.has(raw.logic)) {
        throw new GrammarValidationError('output', 'modifier logic is not in the closed logic vocabulary');
      }
      logic = raw.logic as GrammarLogic;
    }
    const span = readSpan({ start: raw.start, end: raw.end }, path);
    const attachTo = readSpan(raw.attach_to, `${path}.attach_to`);
    if (attachTo.start === span.start && attachTo.end === span.end) {
      throw new GrammarValidationError('output', 'modifier attach_to must not equal the modifier itself');
    }
    modifiers.push({
      start: span.start,
      end: span.end,
      tag,
      ...(logic === undefined ? {} : { logic }),
      attach_to: attachTo,
    });
  }

  for (let i = 0; i < modifiers.length; i += 1) {
    for (let j = i + 1; j < modifiers.length; j += 1) {
      if (overlapsSpan(modifiers[i], modifiers[j])) {
        throw new GrammarValidationError('output', 'structure.modifiers spans must not overlap');
      }
    }
  }
  for (const modifier of modifiers) {
    if (trunk.some((span) => overlapsSpan(span, modifier))) {
      throw new GrammarValidationError('output', 'modifier range must not overlap structure.trunk');
    }
    if (!trunk.some((span) => containsSpan(span, modifier.attach_to))) {
      throw new GrammarValidationError(
        'output',
        'modifier attach_to must be fully contained in one trunk span; nested modifiers are not enabled in grammar-v3',
      );
    }
  }

  const blocks: GrammarSpan[] = [...trunk, ...modifiers];
  for (let index = 0; index < predicates.length; index += 1) {
    if (!blocks.some((span) => containsSpan(span, predicates[index]))) {
      throw new GrammarValidationError(
        'output',
        `structure.predicates[${index}] must be contained in one trunk or modifier span`,
      );
    }
  }
  for (const token of wordTokens) {
    if (!blocks.some((span) => containsSpan(span, token))) {
      throw new GrammarValidationError(
        'output',
        `word token ${JSON.stringify(token.text)} is not covered by trunk or a modifier`,
      );
    }
  }

  trunk.sort((a, b) => a.start - b.start || a.end - b.end);
  predicates.sort((a, b) => a.start - b.start || a.end - b.end);
  modifiers.sort(
    (a, b) =>
      a.start - b.start ||
      a.end - b.end ||
      (a.tag < b.tag ? -1 : a.tag > b.tag ? 1 : 0) ||
      a.attach_to.start - b.attach_to.start ||
      a.attach_to.end - b.attach_to.end,
  );
  return { translation_zh: value.translation_zh.trim(), structure: { trunk, predicates, modifiers } };
}
export function overlaps(a: GrammarAnchor, b: GrammarAnchor): boolean {
  return comparePosition(a.start, b.end) < 0 && comparePosition(b.start, a.end) < 0;
}

/**
 * GET / 写后返回共用的整层构建：当前 parser_version + 当前正文重建 + hash 都对才展示。
 * 其余行保留在库中，只贡献 stale_item_count。
 */
export function buildGrammarLayer(
  body: unknown,
  rows: readonly GrammarStoredItem[],
  parserVersion: string,
): GrammarLayer {
  const items: GrammarLayerItem[] = [];
  let stale = 0;
  for (const row of rows) {
    if (row.parser_version !== parserVersion) {
      stale += 1;
      continue;
    }
    const resolved = resolveAnchor(body, row.anchor);
    if (!resolved.ok || sha256Hex(resolved.text) !== row.text_hash) {
      stale += 1;
      continue;
    }
    let result: GrammarResult;
    try {
      result = validateGeneratedResult(row.result_json, resolved.text);
    } catch {
      stale += 1;
      continue;
    }
    items.push({
      item_id: row.item_id,
      anchor: resolved.anchor,
      text_hash: row.text_hash,
      parser_version: row.parser_version,
      translation_zh: result.translation_zh,
      structure: result.structure,
    });
  }
  items.sort(
    (a, b) =>
      comparePosition(a.anchor.start, b.anchor.start) ||
      comparePosition(a.anchor.end, b.anchor.end) ||
      (a.item_id < b.item_id ? -1 : a.item_id > b.item_id ? 1 : 0),
  );
  return { version: 1, parser_version: parserVersion, items, stale_item_count: stale };
}