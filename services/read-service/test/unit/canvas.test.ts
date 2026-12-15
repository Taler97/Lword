import { describe, expect, it } from 'vitest';
import { AppError, Codes } from '../../src/http/errors.js';
import { MAX_ITEMS, validateAnnotations } from '../../src/domain/canvas.js';
import { estimatedMinutes } from '../../src/domain/time.js';
import { makeBody } from './body.test.js';

const body = makeBody([
  ['The', 'the', 'w_00000001'],
  ['dog', 'dog', 'w_00000002'],
]);

function codeOf(fn: () => unknown): number {
  try {
    fn();
  } catch (error) {
    if (error instanceof AppError) {
      return error.code;
    }
    throw error;
  }
  throw new Error('expected a thrown AppError');
}

describe('validateAnnotations', () => {
  it('五种类型都合法（设计稿 §2.8 示例）', () => {
    const items = [
      { id: 'an_1', type: 'highlight', color: 'yellow', range: { para_idx: 0, sentence_idx: 0, char_start: 0, char_end: 3 } },
      { id: 'an_2', type: 'underline', color: 'blue', range: { para_idx: 0, sentence_idx: 0, char_start: 4, char_end: 7 } },
      { id: 'an_3', type: 'note', color: 'green', text: '为什么用定冠词？', anchor: { para_idx: 0, sentence_idx: 0, char_start: 4, char_end: 4 } },
      {
        id: 'an_4',
        type: 'connector',
        color: 'purple',
        from: { para_idx: 0, sentence_idx: 0, char_start: 0, char_end: 3 },
        to: { para_idx: 0, sentence_idx: 0, char_start: 4, char_end: 7 },
      },
      {
        id: 'an_5',
        type: 'pen',
        color: 'red',
        points: [
          { para_idx: 0, sentence_idx: 0, char_start: 1 },
          { para_idx: 0, sentence_idx: 0, char_start: 5 },
        ],
      },
    ];
    const normalized = validateAnnotations({ version: 1, items }, body);
    expect(normalized.items).toHaveLength(5);
    expect(normalized.version).toBe(1);
  });

  it('char_end 越界 → 10001', () => {
    const length = body.paragraphs[0].sentences[0].text.length;
    expect(
      codeOf(() =>
        validateAnnotations(
          { items: [{ id: 'x', type: 'highlight', color: 'yellow', range: { para_idx: 0, sentence_idx: 0, char_start: 0, char_end: length + 1 } }] },
          body,
        ),
      ),
    ).toBe(Codes.INVALID_PARAM);
  });

  it('不存在的句子 → 10001', () => {
    expect(
      codeOf(() =>
        validateAnnotations(
          { items: [{ id: 'x', type: 'underline', color: 'blue', range: { para_idx: 0, sentence_idx: 9, char_start: 0, char_end: 1 } }] },
          body,
        ),
      ),
    ).toBe(Codes.INVALID_PARAM);
  });

  it('note 缺文字 → 10001', () => {
    expect(
      codeOf(() =>
        validateAnnotations(
          { items: [{ id: 'x', type: 'note', color: 'green', text: '  ', anchor: { para_idx: 0, sentence_idx: 0, char_start: 0, char_end: 0 } }] },
          body,
        ),
      ),
    ).toBe(Codes.INVALID_PARAM);
  });

  it('pen 少于 2 个点 → 10001', () => {
    expect(
      codeOf(() =>
        validateAnnotations(
          { items: [{ id: 'x', type: 'pen', color: 'red', points: [{ para_idx: 0, sentence_idx: 0, char_start: 1 }] }] },
          body,
        ),
      ),
    ).toBe(Codes.INVALID_PARAM);
  });

  it('未知 type / color → 10001', () => {
    expect(codeOf(() => validateAnnotations({ items: [{ id: 'x', type: 'spray', color: 'yellow' }] }, body))).toBe(
      Codes.INVALID_PARAM,
    );
    expect(
      codeOf(() =>
        validateAnnotations(
          { items: [{ id: 'x', type: 'highlight', color: 'black', range: { para_idx: 0, sentence_idx: 0, char_start: 0, char_end: 1 } }] },
          body,
        ),
      ),
    ).toBe(Codes.INVALID_PARAM);
  });

  it('超过 2000 条 → 10002', () => {
    const items = Array.from({ length: MAX_ITEMS + 1 }, (_, index) => ({
      id: `an_${index}`,
      type: 'highlight',
      color: 'yellow',
      range: { para_idx: 0, sentence_idx: 0, char_start: 0, char_end: 1 },
    }));
    expect(codeOf(() => validateAnnotations({ items }, body))).toBe(Codes.BATCH_TOO_LARGE);
  });

  it('序列化超过 256KB → 10002 且状态码 413', () => {
    const items = Array.from({ length: 1800 }, (_, index) => ({
      id: `an_${index}`,
      type: 'note',
      color: 'green',
      // 2000 字符 × 1800 ≈ 3.6MB（条数未超 2000，字节超限）
      text: 'x'.repeat(2000),
      anchor: { para_idx: 0, sentence_idx: 0, char_start: 0, char_end: 0 },
    }));
    try {
      validateAnnotations({ items }, body);
      throw new Error('expected a thrown AppError');
    } catch (error) {
      expect(error).toBeInstanceOf(AppError);
      expect((error as AppError).code).toBe(Codes.BATCH_TOO_LARGE);
      expect((error as AppError).status).toBe(413);
    }
  });

  it('view_state 原样保留未知字段', () => {
    const normalized = validateAnnotations({ items: [], version: 1, extra: true }, body);
    expect(normalized).toEqual({ version: 1, items: [] });
  });
});

describe('estimatedMinutes', () => {
  it('543 词 / 130 wpm → 5 分钟', () => {
    expect(estimatedMinutes(543, 130)).toBe(5);
  });
  it('至少 1 分钟，空文章 0', () => {
    expect(estimatedMinutes(10, 130)).toBe(1);
    expect(estimatedMinutes(0, 130)).toBe(0);
  });
  it('wpm 非正数抛错', () => {
    expect(() => estimatedMinutes(10, 0)).toThrow();
  });
});
