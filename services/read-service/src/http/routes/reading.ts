import type { FastifyInstance, FastifyReply, FastifyRequest } from 'fastify';
import { z } from 'zod';
import { AppError, Codes, invalidParam, tooLarge, ok } from '../../http/errors.js';
import type { AuthHooks, requireUserId } from '../../http/auth.js';
import { validateAnnotations } from '../../domain/canvas.js';
import { NOTEBOOK_LIMIT, type ReadingService } from '../../service/readings.js';
import type { SrsPort } from '../../clients/srs.js';
import type { WordPort } from '../../clients/word.js';
import type { ReadRepository } from '../../query/repository.js';

const WORD_ID_PATTERN = /^w_\d{8}$/;

const SaveCanvasSchema = z.object({
  base_version: z.number().int().min(0),
  annotations: z.unknown(),
  view_state: z.record(z.unknown()).default({}),
});

const LookupSchema = z.object({
  form: z.string().trim().min(1).max(64),
});

const NotebookSchema = z.object({
  word_ids: z.array(z.string()).min(1),
});

export function registerReadingRoutes(
  app: FastifyInstance,
  deps: {
    service: ReadingService;
    repo: ReadRepository;
    srs: SrsPort;
    word: WordPort;
    auth: AuthHooks;
    userId: typeof requireUserId;
  },
): void {
  const { service, repo, srs, word, userId } = deps;
  const preHandler = deps.auth.user;

  app.get('/read/articles/:article_uid/canvas', { onRequest: preHandler }, async (request: FastifyRequest) => {
    const { article_uid } = request.params as { article_uid: string };
    return ok(await service.getCanvas(userId(request), article_uid));
  });

  app.put('/read/articles/:article_uid/canvas', { onRequest: preHandler }, async (request: FastifyRequest, reply: FastifyReply) => {
    const { article_uid } = request.params as { article_uid: string };
    const parsed = SaveCanvasSchema.safeParse(request.body);
    if (!parsed.success) {
      throw invalidParam('invalid canvas payload', parsed.error.issues);
    }
    const { article, body } = await service.bodyForValidation(article_uid);
    const annotations = validateAnnotations(parsed.data.annotations, body);
    const result = await repo.saveCanvas({
      userId: userId(request),
      articleId: article.id,
      baseVersion: parsed.data.base_version,
      annotations,
      viewState: parsed.data.view_state,
    });
    if (result.conflict) {
      // docs/02 §6：40901 必须把服务端最新画布放进 data，客户端据此静默合并。
      return reply.code(409).send({
        code: Codes.CANVAS_CONFLICT,
        message: 'canvas version conflict',
        data: service.canvasPayload(result.row),
      });
    }
    return ok({
      canvas_version: result.row.canvas_version,
      updated_at: result.row.updated_at.toISOString(),
    });
  });

  app.post('/read/articles/:article_uid/lookup', { onRequest: preHandler }, async (request: FastifyRequest) => {
    const { article_uid } = request.params as { article_uid: string };
    // 文章存在性校验（画布坐标不参与 lookup）。
    await service.assertArticle(article_uid);
    const parsed = LookupSchema.safeParse(request.body);
    if (!parsed.success) {
      throw invalidParam('invalid lookup payload', parsed.error.issues);
    }
    const normalized = await word.normalize(parsed.data.form);
    let wordItem: unknown = null;
    if (normalized.best) {
      const batch = await word.batch([normalized.best.word_id]);
      wordItem = batch.items[0] ?? null;
    }
    return ok({
      form: normalized.form,
      word: wordItem,
      matched: normalized.matched,
      ambiguous: normalized.ambiguous,
      found: wordItem !== null,
    });
  });

  app.post('/read/articles/:article_uid/notebook', { onRequest: preHandler }, async (request: FastifyRequest) => {
    await service.assertArticle((request.params as { article_uid: string }).article_uid);
    const parsed = NotebookSchema.safeParse(request.body);
    if (!parsed.success) {
      throw invalidParam('invalid notebook payload', parsed.error.issues);
    }
    const wordIds = [...new Set(parsed.data.word_ids)];
    if (wordIds.length > NOTEBOOK_LIMIT) {
      throw tooLarge(`notebook accepts at most ${NOTEBOOK_LIMIT} word_ids`, { count: wordIds.length });
    }
    for (const wordId of wordIds) {
      if (!WORD_ID_PATTERN.test(wordId)) {
        throw invalidParam('invalid word_id', { word_id: wordId });
      }
    }
    const added: string[] = [];
    const failed: Array<{ word_id: string; code: number; message: string }> = [];
    for (const wordId of wordIds) {
      try {
        await srs.addNotebook(userId(request), wordId, request.headers.authorization ?? '');
        added.push(wordId);
      } catch (error) {
        failed.push({
          word_id: wordId,
          code: error instanceof AppError ? error.code : Codes.DOWNSTREAM,
          message: error instanceof Error ? error.message : 'downstream error',
        });
      }
    }
    return ok({ added, failed, total: wordIds.length, succeeded: added.length });
  });
}
