import { describe, expect, it } from 'vitest';
import {
  GRAMMAR_LOGIC_TAGS,
  GRAMMAR_TAGS,
  GrammarValidationError,
  anchorHash,
  assertTextLength,
  buildGrammarLayer,
  comparePosition,
  grammarBoundaryOffsets,
  overlaps,
  parseGrammarAnchor,
  resolveAnchor,
  scanGrammarWordTokens,
  sha256Hex,
  validateGeneratedResult,
  type GrammarResult,
  type GrammarStoredItem,
} from '../../src/domain/grammar.js';
import {
  GRAMMAR_PARSER,
  GRAMMAR_SYSTEM_PROMPT,
  buildGrammarCorrectionMessages,
  buildGrammarMessages,
} from '../../src/domain/grammar-version.js';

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
const exampleText =
  'The book that I bought yesterday, which was recommended by my teacher, is very useful because it explains grammar clearly.';
const pos = (para: number, sentence: number, offset: number) => ({
  para_idx: para,
  sentence_idx: sentence,
  offset,
});

const VALID_DESIGN_RESULT: GrammarResult = {
  translation_zh: '我昨天买的、又被老师推荐的那本书非常有用，因为它把语法讲得很清楚。',
  structure: {
    trunk: [
      { start: 0, end: 8 },
      { start: 71, end: 85 },
    ],
    predicates: [
      { start: 16, end: 22 },
      { start: 40, end: 55 },
      { start: 71, end: 73 },
      { start: 97, end: 105 },
    ],
    modifiers: [
      { start: 9, end: 32, tag: '定语从句', attach_to: { start: 0, end: 8 } },
      { start: 34, end: 69, tag: '定语从句', attach_to: { start: 0, end: 8 } },
      {
        start: 86,
        end: 121,
        tag: '状语从句',
        logic: '原因',
        attach_to: { start: 71, end: 85 },
      },
    ],
  },
};

type Loose = {
  translation_zh: string;
  structure: {
    trunk: Array<Record<string, unknown>>;
    predicates: Array<Record<string, unknown>>;
    modifiers: Array<Record<string, unknown>>;
  };
};

function cloneResult(): Loose {
  return JSON.parse(JSON.stringify(VALID_DESIGN_RESULT)) as Loose;
}

function catches(value: unknown, text = exampleText): GrammarValidationError {
  let error: unknown;
  try {
    validateGeneratedResult(value, text);
  } catch (caught) {
    error = caught;
  }
  expect(error).toBeInstanceOf(GrammarValidationError);
  expect((error as GrammarValidationError).reason).toBe('output');
  return error as GrammarValidationError;
}

describe('grammar version primitives', () => {
  it('grammar-v3 / prompt-v3 / schema-v2 绑定结构词表与 qwen3.8-flash', () => {
    expect(GRAMMAR_PARSER).toEqual({
      parserVersion: 'grammar-v3',
      promptVersion: 'prompt-v3',
      schemaVersion: 'schema-v2',
      modelId: 'qwen3.8-flash',
    });
    expect(GRAMMAR_SYSTEM_PROMPT).toContain('14 个标签');
    expect(GRAMMAR_SYSTEM_PROMPT).toContain(GRAMMAR_TAGS.join('、'));
    expect(GRAMMAR_SYSTEM_PROMPT).toContain(GRAMMAR_LOGIC_TAGS.join('、'));
    expect(GRAMMAR_SYSTEM_PROMPT).toContain('不得再输出 labels 或其它字段');
    expect(GRAMMAR_SYSTEM_PROMPT).toContain('不要使用「从句」「短语」「直接宾语」「间接宾语」等词表之外的泛化名称');
    expect(GRAMMAR_SYSTEM_PROMPT).toContain('本版只支持一层挂载');
    expect(GRAMMAR_SYSTEM_PROMPT).toContain('所有英文词元都必须被至少一个 trunk span 或 modifier span 完整覆盖');
  });

  it('词元扫描与边界候选使用 UTF-16 下标，覆盖弯引号、缩写和标点', () => {
    const text = "Don't stop; it’s fine.";
    const tokens = scanGrammarWordTokens(text);
    expect(tokens.map((token) => [token.start, token.end, token.text])).toEqual([
      [0, 5, "Don't"],
      [6, 10, 'stop'],
      [12, 16, 'it’s'],
      [17, 21, 'fine'],
    ]);
    expect(grammarBoundaryOffsets(tokens)).toEqual([0, 5, 6, 10, 12, 16, 17, 21]);
  });

  it('首次消息带原文、词元下标和可用边界，纠错消息带上次原文、错误与 logic 枚举', () => {
    const text = "Don't stop; it’s fine.";
    const first = buildGrammarMessages(text);
    expect(first).toHaveLength(2);
    expect(first[0]).toEqual({ role: 'system', content: GRAMMAR_SYSTEM_PROMPT });
    expect(first[1].content).toContain('原文（长度 ' + text.length + '）：\n' + text + '\n');
    expect(first[1].content).toContain("0-5 Don't\n6-10 stop\n12-16 it’s\n17-21 fine");
    expect(first[1].content).toContain('可用边界整数：0, 5, 6, 10, 12, 16, 17, 21');
    expect(first[1].content.endsWith('只返回规定的 JSON 对象。')).toBe(true);

    const retry = buildGrammarCorrectionMessages(
      text,
      '{"bad":true}',
      'modifier tag is not in the closed grammar vocabulary',
    );
    expect(retry).toHaveLength(4);
    expect(retry.slice(0, 2)).toEqual(first);
    expect(retry[2]).toEqual({ role: 'assistant', content: '{"bad":true}' });
    expect(retry[3].content).toContain(
      '上一个回答未通过校验：modifier tag is not in the closed grammar vocabulary。',
    );
    expect(retry[3].content).toContain(GRAMMAR_TAGS.join('、'));
    expect(retry[3].content).toContain(GRAMMAR_LOGIC_TAGS.join('、'));
    expect(retry[3].content).toContain('start/end 只能使用边界整数，且必须分别是词元的起点和终点。不要输出解释。');
  });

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

  it('仍只允许整句或整段：半句、连续两句、跨段、越界、start=end 均拒绝', () => {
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

describe('validateGeneratedResult (grammar-v3 structure)', () => {
  it('接受设计稿样例：2 段主干、4 个谓语、3 个带挂载点的修饰', () => {
    const result = validateGeneratedResult(VALID_DESIGN_RESULT, exampleText);
    expect(result).toEqual(VALID_DESIGN_RESULT);
    expect(result.structure.trunk).toEqual([
      { start: 0, end: 8 },
      { start: 71, end: 85 },
    ]);
    expect(result.structure.predicates).toHaveLength(4);
    expect(result.structure.modifiers.map((modifier) => modifier.tag)).toEqual([
      '定语从句',
      '定语从句',
      '状语从句',
    ]);
    expect(result.structure.modifiers[2]).toMatchObject({
      logic: '原因',
      attach_to: { start: 71, end: 85 },
    });
    expect(result.structure.modifiers[0]).not.toHaveProperty('logic');
  });

  it('乱序数组按阅读顺序规范化，translation trim，logic:null 规范成省略', () => {
    const value = cloneResult();
    value.translation_zh = '  我昨天买的、又被老师推荐的那本书非常有用，因为它把语法讲得很清楚。 ';
    value.structure.trunk.reverse();
    value.structure.predicates.reverse();
    value.structure.modifiers.reverse();
    (value.structure.modifiers[0] as Record<string, unknown>).logic = null;
    const result = validateGeneratedResult(value, exampleText);
    const expected = JSON.parse(JSON.stringify(VALID_DESIGN_RESULT)) as GrammarResult;
    delete expected.structure.modifiers[2].logic;
    expect(result.translation_zh).toBe(VALID_DESIGN_RESULT.translation_zh);
    expect(result.structure).toEqual(expected.structure);
    expect(result.structure.modifiers[2]).not.toHaveProperty('logic');
  });

  it('拒绝旧 labels 形状、缺失结构、非数组、空翻译与多余字段', () => {
    const oldShape = { translation_zh: 'x', labels: [] };
    expect(catches(oldShape).message).toContain('exactly translation_zh and structure');

    const v = cloneResult();
    (v as unknown as Record<string, unknown>).extra = true;
    expect(catches(v).message).toContain('exactly translation_zh and structure');

    const noStructure = cloneResult();
    delete (noStructure as unknown as Record<string, unknown>).structure;
    expect(catches(noStructure).message).toContain('exactly translation_zh and structure');

    const missing = cloneResult();
    delete (missing.structure as unknown as Record<string, unknown>).predicates;
    expect(catches(missing).message).toContain('trunk, predicates and modifiers');

    const notArray = cloneResult();
    (notArray.structure as unknown as Record<string, unknown>).trunk = 'The book';
    expect(catches(notArray).message).toContain('must be arrays');

    const extra = cloneResult();
    extra.structure.trunk.push({ start: 0, end: 8, tag: '主语' });
    expect(catches(extra).message).toContain('trunk[2] must contain exactly start and end');

    expect(catches({ ...cloneResult(), translation_zh: '   ' }).message).toContain('translation_zh');
    expect(catches({ ...cloneResult(), translation_zh: 7 }).message).toContain('translation_zh');
  });

  it('trunk 与 predicates 不可为空，三项合计最多 200 项', () => {
    const emptyTrunk = cloneResult();
    emptyTrunk.structure.trunk = [];
    expect(catches(emptyTrunk).message).toContain('structure.trunk must contain at least one span');

    const emptyPredicates = cloneResult();
    emptyPredicates.structure.predicates = [];
    expect(catches(emptyPredicates).message).toContain('structure.predicates must contain at least one span');

    const tooMany = cloneResult();
    tooMany.structure.trunk = Array.from({ length: 201 }, () => ({ start: 0, end: 8 }));
    expect(catches(tooMany).message).toContain('200 items');
  });

  it('拒绝越界、反向、零长、非整数、空白边、半词或代理对边界', () => {
    const badCases: Array<[Loose, RegExp]> = [];
    const add = (mutate: (value: Loose) => void, pattern: RegExp) => {
      const value = cloneResult();
      mutate(value);
      badCases.push([value, pattern]);
    };

    add((v) => { v.structure.trunk[0].end = 123; }, /outside the selected text/);
    add((v) => { v.structure.trunk[0].start = 8; v.structure.trunk[0].end = 0; }, /outside the selected text/);
    add((v) => { v.structure.trunk[0].start = v.structure.trunk[0].end; }, /outside the selected text/);
    add((v) => { v.structure.trunk[0].end = 7.5; }, /must be integers/);
    add((v) => { v.structure.modifiers[0].start = 8; }, /leading or trailing whitespace/);
    add((v) => { v.structure.trunk[0].end = 9; }, /leading or trailing whitespace/);
    add((v) => { v.structure.trunk[0].end = 7; }, /word-token boundaries/);
    add((v) => { v.structure.trunk[0].start = 1; }, /word-token boundaries/);
    add((v) => { v.structure.trunk[0].extra = true; }, /trunk\[0\] must contain exactly start and end/);

    for (const [value, pattern] of badCases) {
      expect(catches(value).message).toMatch(pattern);
    }

    const withEmoji = 'Cats 😺 run.';
    const splitsSurrogate = {
      translation_zh: '猫跑。',
      structure: {
        trunk: [{ start: 0, end: 6 }, { start: 8, end: 11 }],
        predicates: [{ start: 8, end: 11 }],
        modifiers: [],
      },
    };
    expect(catches(splitsSurrogate, withEmoji).message).toContain('surrogate pair');
  });

  it('拒绝主干、谓语、修饰各自的区间重叠', () => {
    const overlapTrunk = cloneResult();
    overlapTrunk.structure.trunk.push({ start: 0, end: 8 });
    expect(catches(overlapTrunk).message).toContain('structure.trunk spans must not overlap');

    const overlapPredicate = cloneResult();
    overlapPredicate.structure.predicates.push({ start: 16, end: 22 });
    expect(catches(overlapPredicate).message).toContain('structure.predicates spans must not overlap');

    const overlapModifier = cloneResult();
    overlapModifier.structure.modifiers.push(JSON.parse(JSON.stringify(overlapModifier.structure.modifiers[0])));
    expect(catches(overlapModifier).message).toContain('structure.modifiers spans must not overlap');

    const modifierIntoTrunk = cloneResult();
    modifierIntoTrunk.structure.modifiers[0].start = 0;
    expect(catches(modifierIntoTrunk).message).toContain('modifier range must not overlap structure.trunk');
  });

  it('每个谓语必须完整落在一个主干或修饰块内，所有英文词元必须被覆盖', () => {
    const crossBoundary = cloneResult();
    crossBoundary.structure.predicates[0] = { start: 0, end: 32 };
    expect(catches(crossBoundary).message).toContain('must be contained in one trunk or modifier span');

    const missingModifier = cloneResult();
    missingModifier.structure.modifiers.pop();
    missingModifier.structure.predicates = missingModifier.structure.predicates.slice(0, 3);
    expect(catches(missingModifier).message).toContain('is not covered by trunk or a modifier');

  });

  it('修饰 tag / logic 封闭词表、attach_to 必须有且非自身，并显式拒绝第二层挂载', () => {
    const badTag = cloneResult();
    badTag.structure.modifiers[0].tag = '从句';
    expect(catches(badTag).message).toContain('modifier tag is not in the closed grammar vocabulary');

    const logicOnNonClause = cloneResult();
    logicOnNonClause.structure.modifiers[0].logic = '原因';
    expect(catches(logicOnNonClause).message).toContain('logic is only allowed on 状语从句');

    const badLogic = cloneResult();
    badLogic.structure.modifiers[2].logic = 'reason';
    expect(catches(badLogic).message).toContain('logic is not in the closed logic vocabulary');

    const missingAttach = cloneResult();
    delete missingAttach.structure.modifiers[0].attach_to;
    expect(catches(missingAttach).message).toContain('optional logic only');

    const selfAttach = cloneResult();
    selfAttach.structure.modifiers[0].attach_to = { start: 9, end: 32 };
    expect(catches(selfAttach).message).toContain('attach_to must not equal the modifier itself');

    const nested = cloneResult();
    nested.structure.modifiers[0].attach_to = { start: 16, end: 22 };
    expect(catches(nested).message).toContain('nested modifiers are not enabled in grammar-v3');

    const outOfTrunk = cloneResult();
    outOfTrunk.structure.modifiers[0].attach_to = { start: 9, end: 13 };
    expect(catches(outOfTrunk).message).toContain('attach_to must be fully contained in one trunk span');
  });
});

describe('buildGrammarLayer', () => {
  const text = 'The dog runs fast.';
  const anchor = { start: pos(0, 0, 0), end: pos(0, 0, 18) };
  const simpleResult: GrammarResult = {
    translation_zh: '狗跑得快。',
    structure: {
      trunk: [{ start: 0, end: 17 }],
      predicates: [{ start: 8, end: 12 }],
      modifiers: [],
    },
  };
  const base: GrammarStoredItem = {
    item_id: 'g_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
    anchor,
    text_hash: sha256Hex(text),
    parser_version: GRAMMAR_PARSER.parserVersion,
    result_json: simpleResult,
  };
  const bodyOne = { paragraphs: [{ sentences: [{ text, tokens: [] }] }] };

  it('只返回 parser_version / hash / v3 输出都有效的项，旧 labels 结果算 stale', () => {
    const rows: GrammarStoredItem[] = [
      base,
      { ...base, item_id: 'g_b0000000000000000000000000000000', anchor: { start: pos(0, 0, 0), end: pos(0, 0, 8) } },
      { ...base, item_id: 'g_c0000000000000000000000000000000', parser_version: 'grammar-v2' },
      { ...base, item_id: 'g_d0000000000000000000000000000000', text_hash: '0'.repeat(64) },
      { ...base, item_id: 'g_e0000000000000000000000000000000', result_json: { translation_zh: 'x', labels: [] } },
    ];
    const layer = buildGrammarLayer(bodyOne, rows, GRAMMAR_PARSER.parserVersion);
    expect(layer.items.map((item) => item.item_id)).toEqual([base.item_id]);
    expect(layer.items[0].structure).toEqual(simpleResult.structure);
    expect(layer.items[0]).not.toHaveProperty('labels');
    expect(layer.stale_item_count).toBe(4);
    expect(layer.version).toBe(1);
    expect(layer.parser_version).toBe(GRAMMAR_PARSER.parserVersion);
  });

  it('有效项按 anchor 起点阅读顺序排序', () => {
    const bodyTwo = {
      paragraphs: [{ sentences: [{ text, tokens: [] }, { text: 'It is happy.', tokens: [] }] }],
    };
    const second: GrammarStoredItem = {
      ...base,
      item_id: 'g_f0000000000000000000000000000000',
      anchor: { start: pos(0, 1, 0), end: pos(0, 1, 12) },
      text_hash: sha256Hex('It is happy.'),
      result_json: {
        translation_zh: '它很快乐。',
        structure: {
          trunk: [{ start: 0, end: 11 }],
          predicates: [{ start: 3, end: 5 }],
          modifiers: [],
        },
      },
    };
    const layer = buildGrammarLayer(bodyTwo, [second, base], GRAMMAR_PARSER.parserVersion);
    expect(layer.items.map((item) => item.anchor.start.sentence_idx)).toEqual([0, 1]);
    expect(layer.stale_item_count).toBe(0);
  });
});