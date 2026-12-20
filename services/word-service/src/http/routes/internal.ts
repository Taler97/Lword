import type { FastifyPluginAsync } from 'fastify';
import { z } from 'zod';
import { compareCandidates, isAmbiguous, normalizeQuery, type NormalizeCandidate } from '../../domain/forms.js';
import { parseSenses } from '../../domain/senses.js';
import { deriveWordRef, type WordRef } from '../../domain/wordref.js';
import type { WordRepository } from '../../query/repository.js';
import { groupExamples } from '../../query/examples.js';
import { groupRelations } from '../../query/relations.js';
import type { AuthHooks } from '../auth.js';
import { batchTooLarge, invalidParam, notFound, ok } from '../errors.js';

/** internal/batch items 保留 WordRef 形状，并附加 srs 抽词所需的频段。 */
export type BatchWordItem = WordRef & {
  freq_band: number | null;
  freq_rank: number | null;
};

/** 学习入口只拿频段；不构造 WordRef，也不返回其它词条字段。 */
export type WordBandItem = {
  word_id: string;
  freq_band: number | null;
};

export type InternalRouteOptions = {
  repo: WordRepository;
  auth: AuthHooks;
};

export const INTERNAL_SCOPE = 'word:internal:read';
const WORD_ID_PATTERN = /^w_\d{8}$/;
const MAX_CANDIDATES = 10;
const CANDIDATE_FETCH_LIMIT = 50;
const MAX_BATCH = 100;
const MAX_FREQ_BANDS = 4096;

const WordIdsBodySchema = z.object({ word_ids: z.array(z.string()) });

/** 两个内部批读接口共用的请求校验：先去重，再查数量与 ID 格式；错误形状与旧 /batch 保持一致。 */
const uniqueWordIds = (body: unknown, max: number): string[] => {
  const parsed = WordIdsBodySchema.safeParse(body ?? {});
  if (!parsed.success) {
    throw invalidParam('invalid batch body', parsed.error.issues);
  }
  const unique = [...new Set(parsed.data.word_ids)];
  if (unique.length === 0 || unique.length > max) {
    throw batchTooLarge(`word_ids must contain 1..${max} items`, {
      field: 'word_ids',
      count: unique.length,
    });
  }
  const invalid = unique.filter((id) => !WORD_ID_PATTERN.test(id));
  if (invalid.length > 0) {
    throw invalidParam('word_id must look like w_00000042', {
      field: 'word_ids',
      invalid: invalid.slice(0, 10),
    });
  }
  return unique;
};

const internalRoutes: FastifyPluginAsync<InternalRouteOptions> = async (app, opts) => {
  const preHandler = opts.auth.service(INTERNAL_SCOPE);

  const requireWordId = (value: string): string => {
    if (!WORD_ID_PATTERN.test(value)) {
      throw invalidParam('word_id must look like w_00000042', { field: 'word_id' });
    }
    return value;
  };

  app.get<{ Params: { lemma: string } }>('/by-lemma/:lemma', { preHandler }, async (request) => {
    const lemma = normalizeQuery(request.params.lemma, 'lemma');
    const word = await opts.repo.findWordByLemma(lemma);
    if (!word) {
      throw notFound('lemma not found');
    }
    return ok({ word_id: word.word_uid, lemma: word.lemma, entry_type: word.entry_type });
  });

  app.get('/normalize', { preHandler }, async (request) => {
    const raw = (request.query as { form?: unknown }).form;
    if (typeof raw !== 'string') {
      throw invalidParam('form is required', { field: 'form' });
    }
    const form = normalizeQuery(raw, 'form');
    const rows = await opts.repo.findCandidates(form, CANDIDATE_FETCH_LIMIT);
    const candidates: NormalizeCandidate[] = rows.map((row) => ({
      word_id: row.word_uid,
      lemma: row.lemma,
      hit: row.hit === 'lemma' ? 'lemma' : 'form',
      // 设计稿 §2.5.2：命中词元本身时 form_type 回 'lemma'（库里这行通常没有 type）
      form_type: row.hit === 'lemma' ? (row.form_type ?? 'lemma') : row.form_type,
      freq_band: row.freq_band,
      freq_rank: row.freq_rank,
    }));
    candidates.sort(compareCandidates);
    const truncated = candidates.length > MAX_CANDIDATES;
    const matched = candidates.slice(0, MAX_CANDIDATES);
    const best = matched[0];
    return ok({
      form,
      best: best
        ? { word_id: best.word_id, lemma: best.lemma, hit: best.hit, form_type: best.form_type }
        : null,
      ambiguous: isAmbiguous(matched),
      truncated,
      matched: matched.map((item) => ({ ...item, is_lemma: item.hit === 'lemma' })),
    });
  });

  app.get<{ Params: { word_id: string } }>('/relations/:word_id', { preHandler }, async (request) => {
    const wordId = requireWordId(request.params.word_id);
    const word = await opts.repo.findWord(wordId);
    if (!word) {
      throw notFound();
    }
    return ok(groupRelations(await opts.repo.findRelations(word.id)));
  });

  app.get<{ Params: { word_id: string } }>('/examples/:word_id', { preHandler }, async (request) => {
    const wordId = requireWordId(request.params.word_id);
    const word = await opts.repo.findWord(wordId);
    if (!word) {
      throw notFound();
    }
    return ok(groupExamples(await opts.repo.findExamples(word.id)));
  });

  app.post('/batch', { preHandler }, async (request) => {
    const unique = uniqueWordIds(request.body, MAX_BATCH);

    const rows = await opts.repo.findWordsByRefs(unique);
    const byUid = new Map(rows.map((row) => [row.word_uid, row]));
    const items: BatchWordItem[] = [];
    const missing: string[] = [];
    for (const id of unique) {
      const row = byUid.get(id);
      if (!row) {
        missing.push(id);
        continue;
      }
      items.push({
        ...deriveWordRef({
          word_uid: row.word_uid,
          lemma: row.lemma,
          phonetic_uk: row.phonetic_uk,
          phonetic_us: row.phonetic_us,
          senses: parseSenses(row.senses),
        }),
        freq_band: row.freq_band,
        freq_rank: row.freq_rank,
      });
    }
    return ok({ items, missing });
  });

  app.post('/freq-bands', { preHandler }, async (request) => {
    const unique = uniqueWordIds(request.body, MAX_FREQ_BANDS);
    const rows = await opts.repo.findWordBands(unique);
    const byUid = new Map(rows.map((row) => [row.word_uid, row.freq_band]));
    const items: WordBandItem[] = [];
    const missing: string[] = [];
    for (const id of unique) {
      if (!byUid.has(id)) {
        missing.push(id);
        continue;
      }
      items.push({ word_id: id, freq_band: byUid.get(id) ?? null });
    }
    return ok({ items, missing });
  });
};

export default internalRoutes;
