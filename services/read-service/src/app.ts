import Fastify, { type FastifyInstance } from 'fastify';
import type { Config } from './config.js';
import { authHooks, createJwksVerifier, requireUserId, type TokenVerifier } from './http/auth.js';
import { AppError, Codes, ok, toErrorResponse } from './http/errors.js';
import { registerGuards } from './http/guards.js';
import { registerArticleRoutes } from './http/routes/articles.js';
import { registerReadingRoutes } from './http/routes/reading.js';
import { registerGrammarRoutes } from './http/routes/grammar.js';
import { HttpSrsClient } from './clients/srs.js';
import { HttpWordClient } from './clients/word.js';
import { HttpGrammarGenerator, type GrammarGenerator } from './clients/grammar.js';
import { serviceTokenProvider } from './clients/service-token.js';
import type { ReadRepository } from './query/repository.js';
import { ReadingService } from './service/readings.js';
import { GrammarService } from './service/grammar.js';
import {
  UnavailableGrammarRepository,
  type GrammarRepository,
} from './query/grammar-repository.js';

export type AppDeps = {
  config: Config;
  repo: ReadRepository;
  /** 测试可注入内存替身；不传时按 config 建 HTTP 客户端。 */
  srs?: import('./clients/srs.js').SrsPort;
  word?: import('./clients/word.js').WordPort;
  grammarRepo?: GrammarRepository;
  grammarGenerator?: GrammarGenerator;
  verifier: TokenVerifier;
};

/**
 * 组装 app（不监听）：路由 + 鉴权 + 统一错误信封。
 * 便于契约测试用内存替身直接 buildApp 后 `app.inject()`。
 */
export function buildApp(deps: AppDeps): FastifyInstance {
  const { config, repo, verifier } = deps;
  const tokens = serviceTokenProvider(config);
  const srs = deps.srs ?? new HttpSrsClient(config, tokens);
  const word = deps.word ?? new HttpWordClient(config, tokens);
  const grammarRepo = deps.grammarRepo ?? new UnavailableGrammarRepository();
  const grammarGenerator = deps.grammarGenerator ?? new HttpGrammarGenerator(config);

  const app = Fastify({
    logger: { level: config.logLevel },
    requestTimeout: config.requestTimeoutMs,
    bodyLimit: 256 * 1024 + 16 * 1024,
  });

  registerGuards(app, { rateLimitRps: config.rateLimitRps, concurrencyMax: config.concurrencyMax });

  app.setErrorHandler((error, request, reply) => {
    const isHandlerTimeout =
      typeof error === 'object' &&
      error !== null &&
      (error as { code?: string }).code === 'FST_ERR_HANDLER_TIMEOUT';
    const mapped = isHandlerTimeout
      ? new AppError(502, Codes.GRAMMAR_PARSE_FAILED, 'grammar parse timed out')
      : error;
    const { status, body } = toErrorResponse(mapped, request.id);
    if (status >= 500) {
      request.log.error({ err: error }, 'request failed');
    }
    reply.status(status).send(body);
  });

  app.setNotFoundHandler((_request, reply) => {
    reply.status(404).send({ code: Codes.NOT_FOUND, message: 'route not found', data: null });
  });

  app.get('/healthz', async () => ok({ status: 'ok', service: 'read-service' }));

  app.get('/readyz', async (_request, reply) => {
    try {
      await repo.ping();
      return ok({ status: 'ready', db: 'up' });
    } catch {
      return reply.status(503).send({ code: Codes.UNAVAILABLE, message: 'database unavailable', data: { status: 'degraded', db: 'down' } });
    }
  });

  const service = new ReadingService(config, repo, srs, word);
  const grammarService = new GrammarService({
    config,
    articles: repo,
    grammar: grammarRepo,
    generator: grammarGenerator,
    logger: app.log,
  });
  const auth = authHooks(verifier);

  registerArticleRoutes(app, { service, auth, userId: requireUserId });
  registerReadingRoutes(app, { service, repo, srs, word, auth, userId: requireUserId });
  registerGrammarRoutes(app, { service: grammarService, auth, userId: requireUserId });

  return app;
}

/** 生产入口用：从 config 的 JWKS 构建校验器。 */
export function verifierFromConfig(config: Config): TokenVerifier {
  if (!config.jwksUrl) {
    // 没有 JWKS 就没有可校验的用户身份：所有受保护路由一律 401（P0 部署前用于本地自测接口形状）。
    return async () => {
      throw new Error('AUTH_JWKS_URL is not configured');
    };
  }
  return createJwksVerifier({
    jwksUrl: config.jwksUrl,
    issuer: config.jwtIssuer,
    audience: config.jwtAudience,
  });
}
