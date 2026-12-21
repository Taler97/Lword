import { randomUUID } from 'node:crypto';
import type { FastifyBaseLogger } from 'fastify';
import { GrammarArticleMissingError, type GrammarRepository } from '../query/grammar-repository.js';
import type { ReadRepository } from '../query/repository.js';
import type { GrammarGenerator } from '../clients/grammar.js';
import {
  GrammarValidationError,
  anchorHash,
  assertTextLength,
  buildGrammarLayer,
  resolveAnchor,
  sha256Hex,
  validateGeneratedResult,
  type GrammarAnchor,
  type GrammarLayer,
  type GrammarResult,
} from '../domain/grammar.js';
import {
  GRAMMAR_PARSER,
  buildGrammarCorrectionMessages,
  buildGrammarMessages,
} from '../domain/grammar-version.js';
import { grammarParseFailed, invalidParam, notFound, tooLarge } from '../http/errors.js';
import { ARTICLE_UID_PATTERN } from './readings.js';
import type { Config } from '../config.js';

export type GrammarServiceDeps = {
  config: Config;
  articles: ReadRepository;
  grammar: GrammarRepository;
  generator: GrammarGenerator;
  logger?: Pick<FastifyBaseLogger, 'info' | 'warn'>;
};

type Logger = Pick<FastifyBaseLogger, 'info' | 'warn'>;

class RequestAbortedDuringTransaction extends Error {
  constructor() {
    super('request aborted');
    this.name = 'RequestAbortedDuringTransaction';
  }
}

function waitForGeneration<T>(promise: Promise<T>, signal: AbortSignal): Promise<T> {
  if (signal.aborted) {
    return Promise.reject(new Error('aborted'));
  }
  return new Promise<T>((resolve, reject) => {
    const onAbort = (): void => {
      reject(new Error('aborted'));
    };
    signal.addEventListener('abort', onAbort, { once: true });
    promise.then(
      (value) => {
        signal.removeEventListener('abort', onAbort);
        resolve(value);
      },
      (error: unknown) => {
        signal.removeEventListener('abort', onAbort);
        reject(error);
      },
    );
  });
}

const NOOP_LOGGER: Logger = {
  info: () => undefined,
  warn: () => undefined,
};

export class GrammarService {
  private readonly parserVersion = GRAMMAR_PARSER.parserVersion;
  private readonly logger: Logger;

  constructor(private readonly deps: GrammarServiceDeps) {
    this.logger = deps.logger ?? NOOP_LOGGER;
  }

  private async requireArticle(articleUid: string) {
    if (!ARTICLE_UID_PATTERN.test(articleUid)) {
      throw invalidParam('invalid article_uid', { article_uid: articleUid });
    }
    const article = await this.deps.articles.findArticle(articleUid);
    if (!article) {
      throw notFound('article not found');
    }
    return article;
  }

  async getLayer(userId: bigint, articleUid: string): Promise<GrammarLayer> {
    const article = await this.requireArticle(articleUid);
    const rows = await this.deps.grammar.listItems(userId, article.id);
    return buildGrammarLayer(article.body_json, rows, this.parserVersion);
  }

  async deleteItem(userId: bigint, articleUid: string, itemId: string): Promise<GrammarLayer> {
    const article = await this.requireArticle(articleUid);
    const rows = await this.deps.grammar.deleteItem({
      userId,
      articleId: article.id,
      itemId,
    });
    return buildGrammarLayer(article.body_json, rows, this.parserVersion);
  }

  async parse(
    userId: bigint,
    articleUid: string,
    input: { text: string; anchor: GrammarAnchor },
    requestSignal: AbortSignal,
  ): Promise<GrammarLayer> {
    const startedAt = Date.now();
    const article = await this.requireArticle(articleUid);

    // 1. 先用当前正文重建选区；不匹配 / 非法 anchor 不调模型、不开写事务。
    const resolved = resolveAnchor(article.body_json, input.anchor);
    if (!resolved.ok) {
      throw invalidParam(resolved.message);
    }
    if (resolved.text !== input.text) {
      throw invalidParam('text does not match anchor');
    }
    try {
      assertTextLength(resolved.text);
    } catch (error) {
      if (error instanceof GrammarValidationError) {
        throw tooLarge(error.message, { max_length: 2000 });
      }
      throw error;
    }

    const textHash = sha256Hex(resolved.text);
    const cacheKey = { textHash, parserVersion: this.parserVersion };
    let cacheHit = false;
    let result: GrammarResult | null = null;
    let timeoutSignal: AbortSignal | null = null;
    let attemptCount = 0;

    // 2. 缓存命中也要重跑严格的输出校验；坏缓存按 miss 处理并由新结果覆盖。
    const cached = await this.deps.grammar.getCache(cacheKey);
    if (cached !== null) {
      try {
        result = validateGeneratedResult(cached, resolved.text);
        cacheHit = true;
      } catch {
        this.logger.warn(
          {
            parser_version: this.parserVersion,
            text_hash_prefix: textHash.slice(0, 12),
          },
          'invalid grammar cache entry ignored',
        );
      }
    }

    if (result === null) {
      if (requestSignal.aborted) {
        throw grammarParseFailed('grammar parse aborted');
      }
      timeoutSignal = AbortSignal.timeout(this.deps.config.grammarLlmTimeoutMs);
      const callSignal = AbortSignal.any([requestSignal, timeoutSignal]);
      let messages = buildGrammarMessages(resolved.text);
      try {
        for (let attempt = 1; attempt <= 2; attempt += 1) {
          attemptCount = attempt;
          const content = await waitForGeneration(
            this.deps.generator.generate(messages, { signal: callSignal }),
            callSignal,
          );
          if (callSignal.aborted) {
            break;
          }
          if (content.trim().length === 0) {
            throw new Error('grammar LLM returned no message content');
          }
          try {
            const candidate: unknown = JSON.parse(content);
            result = validateGeneratedResult(candidate, resolved.text);
            break;
          } catch (error) {
            const isJsonError = error instanceof SyntaxError;
            if (!isJsonError && !(error instanceof GrammarValidationError)) {
              throw error;
            }
            if (attempt === 2) {
              throw error;
            }
            messages = buildGrammarCorrectionMessages(
              resolved.text,
              content,
              isJsonError ? '不是合法 JSON' : (error as GrammarValidationError).message,
            );
          }
        }
      } catch (error) {
        this.logger.warn(
          {
            parser_version: this.parserVersion,
            text_hash_prefix: textHash.slice(0, 12),
            cache_hit: false,
            duration_ms: Date.now() - startedAt,
            attempt_count: attemptCount,
            error_name: error instanceof Error ? error.name : 'unknown',
          },
          'grammar generation failed',
        );
        throw grammarParseFailed();
      }

      if (requestSignal.aborted || callSignal.aborted) {
        throw grammarParseFailed('grammar parse aborted');
      }
      if (result === null) {
        throw grammarParseFailed();
      }

      // 共享文本缓存不在用户事务内；先写合法缓存，再写用户 L2。
      await this.deps.grammar.putCache(cacheKey, result);
      if (requestSignal.aborted) {
        throw grammarParseFailed('grammar parse aborted');
      }
    } else if (requestSignal.aborted) {
      throw grammarParseFailed('grammar parse aborted');
    }

    // 3. 短事务写 L2：事务内重读正文、重新验证、持锁替换相交旧项。
    const itemId = `g_${randomUUID().replaceAll('-', '')}`;
    const parserVersion = this.parserVersion;
    let layer: GrammarLayer;
    try {
      const { bodyJson, rows } = await this.deps.grammar.replaceOverlapping({
        userId,
        articleId: article.id,
        itemId,
        anchor: resolved.anchor,
        anchorHash: anchorHash(resolved.anchor),
        textHash,
        parserVersion,
        resultJson: result,
        verifyBody: (freshBody) => {
          if (requestSignal.aborted || timeoutSignal?.aborted) {
            throw new RequestAbortedDuringTransaction();
          }
          const fresh = resolveAnchor(freshBody, resolved.anchor);
          if (!fresh.ok || fresh.text !== input.text) {
            throw new GrammarValidationError('anchor', 'article body changed while parsing grammar');
          }
        },
      });
      layer = buildGrammarLayer(bodyJson, rows, parserVersion);
    } catch (error) {
      if (error instanceof GrammarValidationError) {
        throw invalidParam(error.message);
      }
      if (error instanceof GrammarArticleMissingError) {
        throw notFound('article not found');
      }
      if (error instanceof RequestAbortedDuringTransaction) {
        throw grammarParseFailed('grammar parse aborted');
      }
      throw error;
    }

    this.logger.info(
      {
        parser_version: parserVersion,
        text_hash_prefix: textHash.slice(0, 12),
        cache_hit: cacheHit,
        attempt_count: attemptCount,
        duration_ms: Date.now() - startedAt,
        item_id: itemId,
      },
      'grammar parse completed',
    );
    return layer;
  }
}
