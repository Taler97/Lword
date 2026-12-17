import { describe, expect, it } from 'vitest';
import {
  GRAMMAR_TAGS,
  GrammarValidationError,
  anchorHash,
  assertTextLength,
  buildGrammarLayer,
  comparePosition,
  overlaps,
  parseGrammarAnchor,
  resolveAnchor,
  sha256Hex,
  validateGeneratedResult,
  type GrammarStoredItem,
} from '../../src/domain/grammar.js';

const body = {
  version: 1,
  paragraphs: [
    {
      sentences: [
        { text: 'The dog runs fast. ', tokens: [] },
        { text: 'It is happy.', tokens: [] },
        { text: ' Really.', tokens: [] },
      ],
    },
    { sentences: [{ text: 'A cat sleeps.', tokens: [] }] },
  ],
};

const fullParagraph = 'The dog runs fast. It is happy. Really.';
const pos = (para: number, sentence: number, offset: number) => ({
  para_idx: para,
  sentence_idx: sentence,
  offset,
});

describe('grammar version primitives', () => {
  it('sha256 是 UTF-8 小写 hex，anchorHash 是规范化六元组', () => {
    expect(sha256Hex('abc')).toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
    const anchor = { start: pos(0, 0, 0), end: pos(0, 1, 12) };
    const expected = sha256Hex('[0,0,0,0,1,12]');
    expect(anchorHash(anchor)).toBe(expected);
    expect(anchorHash(anchor)).toHaveLength(64);
  });

  it('阅读顺序比较与区间相交是左闭右开', () => {
    expect(comparePosition(pos(0, 0, 5), pos(0, 1, 0))).toBeLessThan(0);
    expect(comparePosition(pos(0, 1, 0), pos(1, 0, 0))).toBeLessThan(0);
    const a = { start: pos(0, 0, 0), end: pos(0, 0, 5) };
    const touching = { start: pos(0, 0, 5), end: pos(0, 0, 9) };
    const overlap = { start: pos(0, 0, 4), end: pos(0, 1, 2) };
    expect(overlaps(a, touching)).toBe(false);
    expect(overlaps(a, overlap)).toBe(true);
    expect(overlaps(overlap, a)).toBe(true);
  });
});

describe('resolveAnchor', () => {
  it('整句重建 strict slice，不 trim，保留边缘空白', () => {
    const result = resolveAnchor(body, { start: pos(0, 0, 0), end: pos(0, 0, 19) });
    expect(result.ok).toBe(true);
    if (result.ok) {
      expect(result.text).toBe('The dog runs fast. ');
    }
  });

  it('整段按句直接拼接，不在句间补空格', () => {
    const result = resolveAnchor(body, { start: pos(0, 0, 0), end: pos(0, 2, 8) });
    expect(result.ok).toBe(true);
    if (result.ok) {
      expect(result.text).toBe(fullParagraph);
    }
  });

  it('只允许整句或整段：半句、连续两句、跨段、越界、start=end 均拒绝', () => {
    const cases = [
      { start: pos(0, 0, 0), end: pos(0, 0, 7) },
      { start: pos(0, 0, 0), end: pos(0, 1, 12) },
      { start: pos(0, 0, 0), end: pos(1, 0, 13) },
      { start: pos(0, 0, 0), end: pos(0, 0, 20) },
      { start: pos(9, 0, 0), end: pos(9, 0, 1) },
      { start: pos(0, 1, 0), end: pos(0, 1, 0) },
      { start: pos(0, 1, 3), end: pos(0, 1, 12) },
    ];
    for (const anchor of cases) {
      expect(resolveAnchor(body, anchor).ok, JSON.stringify(anchor)).toBe(false);
    }
  });

  it('anchor / 位置严格恰好包含所需字段，负数非整数拒绝', () => {
    expect(resolveAnchor(body, { start: pos(0, 0, 0), end: pos(0, 0, 1), extra: true }).ok).toBe(false);
    expect(resolveAnchor(body, { start: { ...pos(0, 0, 0), extra: 1 }, end: pos(0, 0, 1) }).ok).toBe(false);
    expect(resolveAnchor(body, { start: pos(0, 0, -1), end: pos(0, 0, 1) }).ok).toBe(false);
    expect(resolveAnchor(body, { start: pos(0, 0, 0.5), end: pos(0, 0, 1) }).ok).toBe(false);
    expect(parseGrammarAnchor({ start: pos(0, 0, 0), end: pos(0, 0, 1) })).not.toBeNull();
    expect(parseGrammarAnchor({ start: pos(0, 1, 0), end: pos(0, 0, 1) })).toBeNull();
  });

  it('超过 2000 个 UTF-16 码元时 assertTextLength 报 input_limit', () => {
    expect(() => assertTextLength('a'.repeat(2000))).not.toThrow();
    expect(() => assertTextLength('a'.repeat(2001))).toThrowError(GrammarValidationError);
    try {
      assertTextLength('a'.repeat(2001));
    } catch (error) {
      expect(error).toBeInstanceOf(GrammarValidationError);
      expect((error as GrammarValidationError).reason).toBe('input_limit');
    }
  });
});

describe('validateGeneratedResult', () => {
  const text = 'The dog runs fast.';

  it('合法结果按 start asc / end desc / tag 排序并 trim 翻译', () => {
    expect(GRAMMAR_TAGS).toHaveLength(14);
    const result = validateGeneratedResult(
      {
        translation_zh: '  狗跑得快。 ',
        labels: [
          { tag: '谓语', start: 8, end: 18 },
          { tag: '主语', start: 0, end: 7 },
        ],
      },
      text,
    );
    expect(result.translation_zh).toBe('狗跑得快。');
    expect(result.labels.map((label) => label.tag)).toEqual(['主语', '谓语']);
  });

  it('允许嵌套与首尾相接，拒绝交叉、重复 span、半词边界、空白 span、越界、未知 tag', () => {
    const ok = validateGeneratedResult(
      {
        translation_zh: 'x',
        labels: [
          { tag: '谓语', start: 0, end: 12 },
          { tag: '主语', start: 4, end: 7 },
        ],
      },
      text,
    );
    expect(ok.labels).toHaveLength(2);

    const labels = [
      { tag: '谓语', start: 0, end: 12 },
      { tag: '状语', start: 8, end: 17 },
    ];
    const bad: Array<[unknown, string]> = [
      [{ translation_zh: 'x', labels }, 'crossing'],
      [{ translation_zh: 'x', labels: [{ tag: '主语', start: 4, end: 7 }, { tag: '宾语', start: 4, end: 7 }] }, 'duplicate'],
      [{ translation_zh: 'x', labels: [{ tag: '主语', start: 1, end: 3 }] }, 'word boundary'],
      [{ translation_zh: 'x', labels: [{ tag: '主语', start: 3, end: 4 }] }, 'whitespace'],
      [{ translation_zh: 'x', labels: [{ tag: '主语', start: -1, end: 3 }] }, 'negative'],
      [{ translation_zh: 'x', labels: [{ tag: '主语', start: 0, end: 19 }] }, 'out of range'],
      [{ translation_zh: 'x', labels: [{ tag: '从句', start: 0, end: 3 }] }, 'unknown tag'],
      [{ translation_zh: 'x', labels: [{ tag: '主语', start: 0, end: 3, extra: true }] }, 'extra label key'],
      [{ translation_zh: '   ', labels: [] }, 'empty translation'],
      [{ translation_zh: 'x', labels: [], extra: true }, 'extra root key'],
      [{ translation_zh: 'x', labels: Array.from({ length: 201 }, () => ({ tag: '主语', start: 0, end: 3 })) }, 'too many labels'],
    ];
    for (const [value, label] of bad) {
      expect(() => validateGeneratedResult(value, text), label).toThrowError(GrammarValidationError);
    }
  });
});

describe('buildGrammarLayer', () => {
  const text = 'The dog runs fast.';
  const anchor = { start: pos(0, 0, 0), end: pos(0, 0, 18) };
  const base: GrammarStoredItem = {
    item_id: 'g_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
    anchor,
    text_hash: sha256Hex(text),
    parser_version: 'grammar-v1',
    result_json: { translation_zh: '狗跑得快。', labels: [{ tag: '主语', start: 0, end: 7 }] },
  };
  const bodyOne = { paragraphs: [{ sentences: [{ text, tokens: [] }] }] };

  it('只返回 parser_version / 当前正文/文本 hash / 输出都有效的项', () => {
    const rows: GrammarStoredItem[] = [
      base,
      { ...base, item_id: 'g_b0000000000000000000000000000000', anchor: { start: pos(0, 0, 0), end: pos(0, 0, 8) } },
      { ...base, item_id: 'g_c0000000000000000000000000000000', parser_version: 'grammar-v0' },
      { ...base, item_id: 'g_d0000000000000000000000000000000', text_hash: '0'.repeat(64) },
      { ...base, item_id: 'g_e0000000000000000000000000000000', result_json: { translation_zh: '', labels: [] } },
    ];
    const layer = buildGrammarLayer(bodyOne, rows, 'grammar-v1');
    expect(layer.items.map((item) => item.item_id)).toEqual([base.item_id]);
    expect(layer.stale_item_count).toBe(4);
    expect(layer.version).toBe(1);
    expect(layer.parser_version).toBe('grammar-v1');
  });

  it('有效项按 anchor 起点阅读顺序排序', () => {
    const bodyTwo = {
      paragraphs: [{ sentences: [{ text: 'The dog runs fast.', tokens: [] }, { text: 'It is happy.', tokens: [] }] }],
    };
    const second: GrammarStoredItem = {
      ...base,
      item_id: 'g_f0000000000000000000000000000000',
      anchor: { start: pos(0, 1, 0), end: pos(0, 1, 12) },
      text_hash: sha256Hex('It is happy.'),
      result_json: { translation_zh: '它很快乐。', labels: [{ tag: '主语', start: 0, end: 2 }] },
    };
    const layer = buildGrammarLayer(bodyTwo, [second, base], 'grammar-v1');
    expect(layer.items.map((item) => item.anchor.start.sentence_idx)).toEqual([0, 1]);
    expect(layer.stale_item_count).toBe(0);
  });
});
