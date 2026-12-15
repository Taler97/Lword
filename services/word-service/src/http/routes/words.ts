import { createHash } from 'node:crypto';
import type { FastifyPluginAsync } from 'fastify';
import { z } from 'zod';
import type { TtlLruCache } from '../../cache.js';
import { normalizeQuery } from '../../domain/forms.js';
import type { WordRepository } from '../../query/repository.js';
import { loadWordDetail, searchWords, type WordDetail } from '../../query/words.js';
import type { AuthHooks } from '../auth.js';
import { invalidParam, ok, unavailable } from '../errors.js';

export type WordsRouteOptions = {
  repo: WordRepository;
  auth: AuthHooks;
  cache: TtlLruCache<WordDetail>;
};

const WORD_ID_PATTERN = /^w_\d{8}$/;

export const SearchQuerySchema = z.object({
  q: z.string().optional(),
  page: z.coerce.number().int().optional(),
  page_size: z.coerce.number().int().optional(),
});

const DEFAULT_PAGE_SIZE = 20;
const MAX_PAGE_SIZE = 100;

/** ETag = updated_at 毫秒值 + 响应体哈希前 8 位（设计稿 §2.8）。 */
export function makeEtag(detail: WordDetail): string {
  const digest = createHash('sha256').update(JSON.stringify(detail)).digest('hex').slice(0, 8);
  return `"${new Date(detail.updated_at).getTime()}-${digest}"`;
}

export function parseSearchParams(raw: unknown): { query: string; page: number; pageSize: number } {
  const parsed = SearchQuerySchema.safeParse(raw);
  if (!parsed.success) {
    throw invalidParam('invalid search query', parsed.error.issues);
  }
  const page = parsed.data.page ?? 1;
  const pageSize = parsed.data.page_size ?? DEFAULT_PAGE_SIZE;
  if (page < 1) {
    throw invalidParam('page must be >= 1', { field: 'page' });
  }
  if (pageSize < 1 || pageSize > MAX_PAGE_SIZE) {
    throw invalidParam(`page_size must be 1..${MAX_PAGE_SIZE}`, { field: 'page_size' });
  }
  if (typeof parsed.data.q !== 'string') {
    throw invalidParam('q is required', { field: 'q' });
  }
  return { query: normalizeQuery(parsed.data.q, 'q'), page, pageSize };
}

const wordsRoutes: FastifyPluginAsync<WordsRouteOptions> = async (app, opts) => {
  const requireWordId = (value: string): string => {
    if (!WORD_ID_PATTERN.test(value)) {
      throw invalidParam('word_id must look like w_00000042', { field: 'word_id' });
    }
    return value;
  };

  app.get('/healthz', async () => ok({ status: 'ok', uptime_s: Math.round(process.uptime()) }));

  app.get('/readyz', async () => {
    try {
      await opts.repo.ping();
    } catch {
      throw unavailable();
    }
    return ok({ status: 'ready', db: 'up' });
  });

  app.get<{ Params: { word_id: string } }>(
    '/:word_id',
    { preHandler: opts.auth.user },
    async (request, reply) => {
      const wordId = requireWordId(request.params.word_id);
      let detail = opts.cache.get(wordId);
      const cacheHit = detail !== undefined;
      if (!detail) {
        detail = await loadWordDetail(opts.repo, wordId);
        opts.cache.set(detail.word_id, detail);
      }
      request.log.info(
        { route: 'word_detail', word_id: detail.word_id, cache: cacheHit ? 'hit' : 'miss' },
        'word detail served',
      );
      const etag = makeEtag(detail);
      reply.header('etag', etag).header('cache-control', 'private, max-age=60');
      if (request.headers['if-none-match'] === etag) {
        return reply.status(304).send();
      }
      return ok(detail);
    },
  );

  app.get('/search', { preHandler: opts.auth.user }, async (request) => {
    const params = parseSearchParams(request.query);
    return ok(await searchWords(opts.repo, params));
  });
};

export default wordsRoutes;
