import { z } from 'zod';

/** senses 元素：原样透传，只校验必要字段、按 no 升序（设计稿 §2.3）。 */
export const SenseSchema = z
  .object({
    no: z.number().int(),
    kind: z.enum(['sense', 'domain']).optional(),
    pos: z.string().nullish(),
    pos_source: z.string().nullish(),
    zh: z.string().nullish(),
    en: z.string().nullish(),
    domain: z.string().nullish(),
    domain_zh: z.string().nullish(),
    phonetic_uk: z.string().nullish(),
    needs_review: z.boolean().nullish(),
  })
  .passthrough();

export type Sense = z.infer<typeof SenseSchema>;

const SensesSchema = z.array(SenseSchema);

export function parseSenses(raw: unknown): Sense[] {
  const parsed = SensesSchema.safeParse(raw);
  if (!parsed.success) {
    return [];
  }
  return [...parsed.data].sort((a, b) => a.no - b.no);
}

export const WordFormSchema = z
  .object({
    form: z.string(),
    norm: z.string().optional(),
    type: z.string().optional(),
    lemma: z.boolean().optional(),
  })
  .passthrough();

const FormsSchema = z.array(WordFormSchema);

export type WordForm = z.infer<typeof WordFormSchema>;

/** 词形表：过滤掉命中自身词元的那条（lemma=true），其余原样给前端。 */
export function parseForms(raw: unknown): WordForm[] {
  const parsed = FormsSchema.safeParse(raw);
  if (!parsed.success) {
    return [];
  }
  return parsed.data.filter((item) => item.lemma !== true);
}

export function parseTags(raw: unknown): string[] {
  const parsed = z.array(z.string()).safeParse(raw);
  return parsed.success ? parsed.data : [];
}
