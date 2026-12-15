import { z } from 'zod';

/** body_json v1：`{version:1, paragraphs:[{sentences:[{text, tokens:[{text,start,end,lemma,word_uid}]}]}]}`。 */

export const TokenSchema = z.object({
  text: z.string(),
  start: z.number().int().nonnegative(),
  end: z.number().int().nonnegative(),
  lemma: z.string(),
  word_uid: z.string().nullable().optional(),
});

export const SentenceSchema = z.object({
  text: z.string(),
  tokens: z.array(TokenSchema).default([]),
});

export const ParagraphSchema = z.object({
  sentences: z.array(SentenceSchema).default([]),
});

export const BodySchema = z.object({
  version: z.number().int().optional(),
  paragraphs: z.array(ParagraphSchema).default([]),
});

export type BodyToken = z.infer<typeof TokenSchema>;
export type BodySentence = z.infer<typeof SentenceSchema>;
export type ArticleBody = z.infer<typeof BodySchema>;

/** 解析失败返回空 body，不让坏数据把整篇 500；生词率此时为 null。 */
export function parseBody(raw: unknown): ArticleBody {
  const parsed = BodySchema.safeParse(raw);
  return parsed.success ? parsed.data : { paragraphs: [] };
}

export function collectTokens(body: ArticleBody): BodyToken[] {
  const tokens: BodyToken[] = [];
  for (const paragraph of body.paragraphs) {
    for (const sentence of paragraph.sentences) {
      tokens.push(...sentence.tokens);
    }
  }
  return tokens;
}

export type LemmaFact = {
  lemma: string;
  /** 同一 lemma 在不同 token 上一致；只要有 token 命中了 uid 就取它（说明词库有这个形态）。 */
  wordUid: string | null;
  count: number;
};

/**
 * 去重词元（分母）。OOV 的 lemma 也要收进来——`lemma_index` 不含 OOV，
 * 用它当分母会系统性低估生词率（设计稿 §2.11）。
 */
export function distinctLemmas(tokens: BodyToken[]): LemmaFact[] {
  const byLemma = new Map<string, LemmaFact>();
  for (const token of tokens) {
    if (token.lemma.length === 0) {
      continue;
    }
    const existing = byLemma.get(token.lemma);
    const uid = token.word_uid ?? null;
    if (!existing) {
      byLemma.set(token.lemma, { lemma: token.lemma, wordUid: uid, count: 1 });
      continue;
    }
    existing.count += 1;
    if (existing.wordUid === null && uid !== null) {
      existing.wordUid = uid;
    }
  }
  return [...byLemma.values()];
}

/** 句长（char_end 的上界）；坐标越界返回 null。 */
export function sentenceLength(body: ArticleBody, paraIdx: number, sentenceIdx: number): number | null {
  const sentence = body.paragraphs[paraIdx]?.sentences[sentenceIdx];
  return sentence ? sentence.text.length : null;
}

export function wordCount(body: ArticleBody): number {
  return collectTokens(body).filter((token) => token.text.trim().length > 0).length;
}
