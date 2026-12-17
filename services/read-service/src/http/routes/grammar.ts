import type { FastifyInstance, FastifyRequest } from 'fastify';
import { z } from 'zod';
import type { AuthHooks } from '../auth.js';
import { invalidParam, ok } from '../errors.js';
import type { GrammarService } from '../../service/grammar.js';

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
    { onRequest: preHandler, handlerTimeout: 25_000 },
    async (request) => {
      const { article_uid } = request.params as { article_uid: string };
      const parsed = ParseSchema.safeParse(request.body);
      if (!parsed.success) {
        throw invalidParam('invalid grammar parse payload', parsed.error.issues);
      }
      return ok(await service.parse(userId(request), article_uid, parsed.data, request.signal));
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
