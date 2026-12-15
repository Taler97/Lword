import { randomUUID } from 'node:crypto';
import Fastify, { type FastifyInstance } from 'fastify';
import { TtlLruCache } from './cache.js';
import type { Config } from './config.js';
import { authHooks, type TokenVerifier } from './http/auth.js';
import { Codes, toErrorResponse } from './http/errors.js';
import { registerGuards } from './http/guards.js';
import internalRoutes from './http/routes/internal.js';
import wordsRoutes from './http/routes/words.js';
import type { WordRepository } from './query/repository.js';
import type { WordDetail } from './query/words.js';

export type AppDeps = {
  config: Config;
  repo: WordRepository;
  verifier: TokenVerifier;
  /** 测试可注入固定时钟，生产不传。 */
  now?: () => number;
  /** 测试关掉日志，避免污染断言输出。 */
  logger?: false;
};

export type AppBundle = {
  app: FastifyInstance;
  cache: TtlLruCache<WordDetail>;
};

/**
 * 装配 Fastify：错误信封、限流/并发保护、鉴权、两组路由。
 * 依赖（repo / verifier）由外部注入，契约测试可完全脱离数据库与 JWKS。
 */
export async function buildApp(deps: AppDeps): Promise<AppBundle> {
  const { config } = deps;
  const app = Fastify({
    logger: deps.logger === false ? false : { level: config.logLevel },
    bodyLimit: 64 * 1024,
    requestTimeout: config.requestTimeoutMs,
    genReqId: () => randomUUID(),
  });

  app.setErrorHandler((error, request, reply) => {
    const { status, body } = toErrorResponse(error, request.id);
    if (status >= 500) {
      request.log.error({ err: error, route: request.url }, 'request failed');
    } else if (status !== 404) {
      request.log.warn({ code: body.code, message: body.message }, 'request rejected');
    }
    reply.status(status).send(body);
    return undefined;
  });

  app.setNotFoundHandler((request, reply) => {
    reply.status(404).send({
      code: Codes.NOT_FOUND,
      message: `route not found: ${request.method} ${request.url}`,
      data: null,
    });
    return undefined;
  });

  registerGuards(app, {
    rateLimitRps: config.rateLimitRps,
    concurrencyMax: config.concurrencyMax,
  });

  const auth = authHooks(deps.verifier);
  const cache = new TtlLruCache<WordDetail>(config.cacheMax, config.cacheTtlMs, deps.now ?? Date.now);

  await app.register(wordsRoutes, { prefix: '/words', repo: deps.repo, auth, cache });
  await app.register(internalRoutes, { prefix: '/words/internal', repo: deps.repo, auth });

  return { app, cache };
}
