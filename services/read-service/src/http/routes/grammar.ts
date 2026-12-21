import type { FastifyInstance, FastifyRequest } from 'fastify';
import { z } from 'zod';
import type { AuthHooks } from '../auth.js';
import { grammarParseFailed, invalidParam, ok } from '../errors.js';
import type { GrammarService } from '../../service/grammar.js';

const GRAMMAR_PARSE_HANDLER_TIMEOUT_MS = 25_000;

const PositionSchema = z
  .object({
    para_idx: z.number().int().nonnegative(),
    sentence_idx: z.number().int().nonnegative(),
    offset: z.number().int().nonnegative(),
  })
  .strict();

const AnchorSchema = z
  .object({
    start: PositionSchema,
    end: PositionSchema,
  })
  .strict();

const ParseSchema = z
  .object({
    text: z.string(),
    anchor: AnchorSchema,
  })
  .strict();

export function registerGrammarRoutes(
  app: FastifyInstance,
  deps: { service: GrammarService; auth: AuthHooks; userId: (request: FastifyRequest) => bigint },
): void {
  const { service, userId } = deps;
  const preHandler = deps.auth.user;

  app.get('/read/articles/:article_uid/grammar', { onRequest: preHandler }, async (request) => {
    const { article_uid } = request.params as { article_uid: string };
    return ok(await service.getLayer(userId(request), article_uid));
  });

  app.post(
    '/read/articles/:article_uid/grammar/parse',
    { onRequest: preHandler },
    async (request, reply) => {
      const { article_uid } = request.params as { article_uid: string };
      const parsed = ParseSchema.safeParse(request.body);
      if (!parsed.success) {
        throw invalidParam('invalid grammar parse payload', parsed.error.issues);
      }

      // Fastify 5.12.x 的 request.signal 会在正常请求体读完后随 IncomingMessage close 一起 abort，
      // 不能用它判断客户端是否离开。response close 时 response 还没写完（writableFinished=false）才是真的提前断开。
      const disconnect = new AbortController();
      const onClose = (): void => {
        if (!reply.raw.writableFinished) disconnect.abort();
      };
      reply.raw.once('close', onClose);

      // 保持原设计稿的 25 秒解析兜底（不是全局 requestTimeout 的 5/10 秒收包时限）。
      const timeout = new AbortController();
      const timer = setTimeout(() => timeout.abort(), GRAMMAR_PARSE_HANDLER_TIMEOUT_MS);
      timer.unref();
      const signal = AbortSignal.any([disconnect.signal, timeout.signal]);
      try {
        return ok(await service.parse(userId(request), article_uid, parsed.data, signal));
      } catch (error) {
        if (timeout.signal.aborted && !disconnect.signal.aborted) {
          throw grammarParseFailed('grammar parse timed out');
        }
        throw error;
      } finally {
        clearTimeout(timer);
        reply.raw.off('close', onClose);
      }
    },
  );

  app.delete(
    '/read/articles/:article_uid/grammar/items/:item_id',
    { onRequest: preHandler },
    async (request) => {
      const { article_uid, item_id } = request.params as { article_uid: string; item_id: string };
      return ok(await service.deleteItem(userId(request), article_uid, item_id));
    },
  );
}
