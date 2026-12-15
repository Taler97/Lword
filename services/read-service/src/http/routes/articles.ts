import type { FastifyInstance, FastifyRequest } from 'fastify';
import { z } from 'zod';
import { invalidParam, ok } from '../../http/errors.js';
import type { AuthHooks, requireUserId } from '../../http/auth.js';
import { PAGE_SIZE_DEFAULT, PAGE_SIZE_MAX, type ReadingService } from '../../service/readings.js';

const LEVELS = ['easy', 'moderate', 'challenging', 'hard'] as const;

const ListQuerySchema = z.object({
  level: z.union([z.string(), z.array(z.string())]).optional(),
  page: z.coerce.number().int().min(1).default(1),
  page_size: z.coerce.number().int().min(1).max(PAGE_SIZE_MAX).default(PAGE_SIZE_DEFAULT),
  sort: z.enum(['recommended', 'newest']).default('recommended'),
});

const ReportQuerySchema = z.object({
  preview_limit: z.coerce.number().int().min(1).max(50).default(24),
});

function parseLevels(raw: string | string[] | undefined): string[] {
  if (raw === undefined) {
    return [];
  }
  const values = (Array.isArray(raw) ? raw : [raw])
    .flatMap((value) => value.split(','))
    .map((value) => value.trim())
    .filter((value) => value.length > 0);
  for (const value of values) {
    if (!(LEVELS as readonly string[]).includes(value)) {
      throw invalidParam('invalid level', { level: value, allowed: LEVELS });
    }
  }
  return values;
}

export function registerArticleRoutes(
  app: FastifyInstance,
  deps: { service: ReadingService; auth: AuthHooks; userId: typeof requireUserId },
): void {
  const { service, userId } = deps;
  const preHandler = deps.auth.user;

  app.get('/read/articles', { onRequest: preHandler }, async (request: FastifyRequest) => {
    const parsed = ListQuerySchema.safeParse(request.query);
    if (!parsed.success) {
      throw invalidParam('invalid query', parsed.error.issues);
    }
    const query = parsed.data;
    const result = await service.list(userId(request), {
      levels: parseLevels(query.level),
      page: query.page,
      pageSize: query.page_size,
      sort: query.sort,
    });
    return ok(result);
  });

  app.get('/read/articles/:article_uid', { onRequest: preHandler }, async (request: FastifyRequest) => {
    const { article_uid } = request.params as { article_uid: string };
    return ok(await service.detail(userId(request), article_uid));
  });

  app.get('/read/articles/:article_uid/report', { onRequest: preHandler }, async (request: FastifyRequest) => {
    const parsed = ReportQuerySchema.safeParse(request.query);
    if (!parsed.success) {
      throw invalidParam('invalid query', parsed.error.issues);
    }
    const { article_uid } = request.params as { article_uid: string };
    return ok(await service.report(userId(request), article_uid, parsed.data.preview_limit));
  });

  app.get('/read/articles/:article_uid/new-word-rate', { onRequest: preHandler }, async (request: FastifyRequest) => {
    const { article_uid } = request.params as { article_uid: string };
    return ok(await service.liveRate(userId(request), article_uid));
  });
}
