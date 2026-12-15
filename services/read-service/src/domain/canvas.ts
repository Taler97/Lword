import { z } from 'zod';
import { invalidParam, tooLarge } from '../http/errors.js';
import { sentenceLength, type ArticleBody } from './body.js';

/** 标注 JSON v1（设计稿 §2.8）：只存文字锚点，不存像素。 */
export const ANNOTATION_TYPES = ['highlight', 'underline', 'circle', 'note', 'connector', 'pen'] as const;
export const ANNOTATION_COLORS = ['yellow', 'green', 'blue', 'pink', 'purple', 'red', 'orange'] as const;

export const MAX_ITEMS = 2000;
export const MAX_BYTES = 256 * 1024;

const RangeSchema = z.object({
  para_idx: z.number().int().nonnegative(),
  sentence_idx: z.number().int().nonnegative(),
  char_start: z.number().int().nonnegative(),
  char_end: z.number().int().nonnegative(),
});

const PointSchema = z.object({
  para_idx: z.number().int().nonnegative(),
  sentence_idx: z.number().int().nonnegative(),
  char_start: z.number().int().nonnegative(),
});

const ItemSchema = z
  .object({
    id: z.string().min(1).max(64),
    type: z.enum(ANNOTATION_TYPES),
    color: z.enum(ANNOTATION_COLORS),
    range: RangeSchema.optional(),
    anchor: RangeSchema.optional(),
    from: RangeSchema.optional(),
    to: RangeSchema.optional(),
    points: z.array(PointSchema).optional(),
    text: z.string().max(2000).optional(),
  })
  .passthrough();

const AnnotationsSchema = z.object({
  version: z.number().int().optional(),
  items: z.array(ItemSchema).default([]),
});

export type AnnotationItem = z.infer<typeof ItemSchema>;
export type Annotations = { version: 1; items: AnnotationItem[] };

/** view_state 仅回显、不解释语义（前端自用），只要求是对象。 */
export const ViewStateSchema = z.record(z.unknown());

function assertRange(body: ArticleBody, range: AnnotationItem['range'], where: string): void {
  if (!range) {
    throw invalidParam(`annotation missing ${where}`, { field: where });
  }
  const length = sentenceLength(body, range.para_idx, range.sentence_idx);
  if (length === null) {
    throw invalidParam(`annotation ${where} points to a missing sentence`, {
      para_idx: range.para_idx,
      sentence_idx: range.sentence_idx,
    });
  }
  if (range.char_start > range.char_end || range.char_end > length) {
    throw invalidParam(`annotation ${where} out of sentence bounds`, {
      char_start: range.char_start,
      char_end: range.char_end,
      sentence_length: length,
    });
  }
}

/**
 * 校验并归一标注。越界/缺字段 → 10001；超过条数或字节上限 → 10002。
 * 返回的对象是「服务端写库的唯一形状」，未知字段原样保留（前端可带自己的扩展）。
 */
export function validateAnnotations(raw: unknown, body: ArticleBody): Annotations {
  const parsed = AnnotationsSchema.safeParse(raw);
  if (!parsed.success) {
    throw invalidParam('invalid annotations', parsed.error.issues);
  }
  const items = parsed.data.items;
  if (items.length > MAX_ITEMS) {
    throw tooLarge(`annotations must contain at most ${MAX_ITEMS} items`, { count: items.length });
  }

  for (const item of items) {
    switch (item.type) {
      case 'highlight':
      case 'underline':
      case 'circle':
        assertRange(body, item.range, 'range');
        break;
      case 'note': {
        assertRange(body, item.anchor, 'anchor');
        if (!item.text || item.text.trim().length === 0) {
          throw invalidParam('note annotation requires non-empty text', { id: item.id });
        }
        break;
      }
      case 'connector':
        assertRange(body, item.from, 'from');
        assertRange(body, item.to, 'to');
        break;
      case 'pen': {
        const points = item.points ?? [];
        if (points.length < 2) {
          throw invalidParam('pen annotation requires at least 2 points', { id: item.id, count: points.length });
        }
        for (const point of points) {
          const length = sentenceLength(body, point.para_idx, point.sentence_idx);
          if (length === null) {
            throw invalidParam('pen point points to a missing sentence', {
              para_idx: point.para_idx,
              sentence_idx: point.sentence_idx,
            });
          }
          if (point.char_start > length) {
            throw invalidParam('pen point out of sentence bounds', {
              char_start: point.char_start,
              sentence_length: length,
            });
          }
        }
        break;
      }
    }
  }

  const normalized: Annotations = { version: 1, items };
  const bytes = Buffer.byteLength(JSON.stringify(normalized), 'utf8');
  if (bytes > MAX_BYTES) {
    // 设计稿 §2.8：超过 256KB → 413（code 仍为 10002）。
    throw tooLarge(`annotations must be at most ${MAX_BYTES} bytes`, { bytes }, 413);
  }
  return normalized;
}
