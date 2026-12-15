import type { Config } from '../config.js';
import { TtlLruCache } from '../cache.js';
import { invalidParam, notFound } from '../http/errors.js';
import { parseBody, wordCount, type ArticleBody, type LemmaFact } from '../domain/body.js';
import { distinctLemmas, collectTokens } from '../domain/body.js';
import {
  classifyRate,
  compareNewest,
  compareRecommended,
  computeRate,
  inComfortBand,
  upperBoundRate,
  type Rankable,
  type RateCounts,
  type StatesView,
} from '../domain/rate.js';
import { estimatedMinutes } from '../domain/time.js';
import type { ArticleMeta, CanvasRow, ReadRepository } from '../query/repository.js';
import type { SrsPort } from '../clients/srs.js';
import type { WordPort } from '../clients/word.js';

export const PAGE_SIZE_DEFAULT = 20;
export const PAGE_SIZE_MAX = 50;
export const PREVIEW_LIMIT_DEFAULT = 24;
export const PREVIEW_LIMIT_MAX = 50;
export const NOTEBOOK_LIMIT = 20;
export const ARTICLE_UID_PATTERN = /^a_\d{6,9}$/;

export type ListQuery = {
  levels: string[];
  page: number;
  pageSize: number;
  sort: 'recommended' | 'newest';
};

export type RateView = RateCounts & {
  readability: ReturnType<typeof classifyRate>;
  in_comfort_band: boolean;
  computed_at: string;
};

function fnv1a(input: string): string {
  let hash = 0x811c9dc5;
  for (let index = 0; index < input.length; index += 1) {
    hash ^= input.charCodeAt(index);
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  return hash.toString(16);
}

export class ReadingService {
  private readonly cache: TtlLruCache<unknown>;
  private readonly bodies = new Map<string, ArticleBody>();

  constructor(
    private readonly config: Config,
    private readonly repo: ReadRepository,
    private readonly srs: SrsPort,
    private readonly word: WordPort,
  ) {
    this.cache = new TtlLruCache<unknown>(5000, config.rateCacheTtlMs);
  }

  /** body_json → 解析结果，按 (article_uid, updated_at) 在进程内记忆化。 */
  private bodyOf(meta: ArticleMeta): ArticleBody {
    const key = `${meta.article_uid}@${meta.updated_at.toISOString()}`;
    const cached = this.bodies.get(key);
    if (cached) {
      return cached;
    }
    const parsed = parseBody(meta.body_json);
    this.bodies.set(key, parsed);
    if (this.bodies.size > 200) {
      const oldest = this.bodies.keys().next();
      if (!oldest.done) {
        this.bodies.delete(oldest.value);
      }
    }
    return parsed;
  }

  private lemmasOf(meta: ArticleMeta): LemmaFact[] {
    return distinctLemmas(collectTokens(this.bodyOf(meta)));
  }

  /** srs 不可用 → degraded，用一个空视图走上界口径。 */
  private async loadStates(userId: bigint, wordUids: string[]): Promise<{ states: StatesView; degraded: boolean }> {
    if (wordUids.length === 0) {
      return { states: new Map(), degraded: false };
    }
    const sorted = [...new Set(wordUids)].sort();
    const key = `states:${userId}:${fnv1a(sorted.join(','))}`;
    const cached = this.cache.get(key) as StatesView | undefined;
    if (cached) {
      return { states: cached, degraded: false };
    }
    try {
      const states = await this.srs.statesBatch(userId, sorted);
      this.cache.set(key, states);
      return { states, degraded: false };
    } catch {
      return { states: new Map(), degraded: true };
    }
  }

  private countsFor(lemmas: LemmaFact[], states: StatesView, degraded: boolean): RateCounts {
    return degraded ? upperBoundRate(lemmas) : computeRate(lemmas, states);
  }

  private toRateView(counts: RateCounts, computedAt = new Date()): RateView {
    return {
      ...counts,
      readability: classifyRate(counts.new_word_rate),
      in_comfort_band: inComfortBand(counts.new_word_rate),
      computed_at: computedAt.toISOString(),
    };
  }

  /** 校验 article_uid 格式并取文章；不存在 → 404（路由可直接复用）。 */
  async assertArticle(articleUid: string): Promise<ArticleMeta> {
    if (!ARTICLE_UID_PATTERN.test(articleUid)) {
      throw invalidParam('invalid article_uid', { article_uid: articleUid });
    }
    const article = await this.repo.findArticle(articleUid);
    if (!article) {
      throw notFound('article not found', { article_uid: articleUid });
    }
    return article;
  }

  async list(userId: bigint, query: ListQuery): Promise<{ items: unknown[]; total: number; page: number; page_size: number; cache: { degraded: boolean; computed_at: string } }> {
    const metas = await this.repo.listArticles(query.levels);
    const lemmasByArticle = new Map<string, LemmaFact[]>();
    const allUids: string[] = [];
    for (const meta of metas) {
      const lemmas = this.lemmasOf(meta);
      lemmasByArticle.set(meta.article_uid, lemmas);
      for (const fact of lemmas) {
        if (fact.wordUid) {
          allUids.push(fact.wordUid);
        }
      }
    }
    const { states, degraded } = await this.loadStates(userId, allUids);
    const canvasIds = await this.repo.canvasArticleIds(userId);
    const computedAt = new Date();

    const rows = metas.map((meta) => {
      const lemmas = lemmasByArticle.get(meta.article_uid) ?? [];
      const counts = this.countsFor(lemmas, states, degraded);
      const rate = this.toRateView(counts, computedAt);
      const body = this.bodyOf(meta);
      return {
        article_uid: meta.article_uid,
        created_at: meta.created_at.toISOString(),
        rankable: {
          article_uid: meta.article_uid,
          level: meta.level ?? 'easy',
          word_count: meta.word_count || wordCount(body),
          new_word_rate: rate.new_word_rate,
          in_comfort_band: rate.in_comfort_band,
        } satisfies Rankable,
        item: {
          article_uid: meta.article_uid,
          title: meta.title,
          level: meta.level,
          word_count: meta.word_count || wordCount(body),
          distinct_lemma_count: rate.distinct_lemma_count,
          new_word_count: rate.new_word_count,
          new_word_rate: rate.new_word_rate,
          readability: rate.readability,
          in_comfort_band: rate.in_comfort_band,
          author: meta.author,
          source_url: meta.source_url,
          license: meta.license,
          has_canvas: canvasIds.has(meta.id),
          estimated_minutes: estimatedMinutes(meta.word_count, this.config.readingWpm),
        },
      };
    });

    if (query.sort === 'newest') {
      rows.sort((a, b) => compareNewest(a, b));
    } else {
      rows.sort((a, b) => compareRecommended(a.rankable, b.rankable));
    }

    const total = rows.length;
    const start = (query.page - 1) * query.pageSize;
    const items = rows.slice(start, start + query.pageSize).map((row) => row.item);
    return {
      items,
      total,
      page: query.page,
      page_size: query.pageSize,
      cache: { degraded, computed_at: computedAt.toISOString() },
    };
  }

  async detail(userId: bigint, articleUid: string): Promise<Record<string, unknown>> {
    const article = await this.assertArticle(articleUid);
    const canvas = await this.repo.getCanvas(userId, article.id);
    const body = await this.persistedBody(article);
    return {
      article_uid: article.article_uid,
      title: article.title,
      level: article.level,
      word_count: article.word_count,
      author: article.author,
      source_url: article.source_url,
      license: article.license,
      created_at: article.created_at.toISOString(),
      updated_at: article.updated_at.toISOString(),
      body,
      canvas_version: canvas?.canvas_version ?? 0,
      canvas_updated_at: canvas ? canvas.updated_at.toISOString() : null,
    };
  }

  private async persistedBody(article: ArticleMeta): Promise<ArticleBody> {
    // 详情/标注要原样透传 body_json（不做二次裁剪，避免和画布坐标错位）。
    return article.body_json as ArticleBody;
  }

  /** 完整 body（含 sentences），用于画布越界校验。 */
  async bodyForValidation(articleUid: string): Promise<{ article: ArticleMeta; body: ArticleBody }> {
    const article = await this.assertArticle(articleUid);
    return { article, body: this.bodyOf(article) };
  }

  async report(userId: bigint, articleUid: string, previewLimit: number): Promise<Record<string, unknown>> {
    const article = await this.assertArticle(articleUid);
    const lemmas = this.lemmasOf(article);
    const uids = lemmas.map((fact) => fact.wordUid).filter((uid): uid is string => Boolean(uid));
    const { states, degraded } = await this.loadStates(userId, uids);
    const counts = this.countsFor(lemmas, states, degraded);
    const rate = this.toRateView(counts);

    const newLemmas = degraded
      ? []
      : lemmas.filter((fact) => {
          if (fact.wordUid === null) {
            return true;
          }
          const state = states.get(fact.wordUid);
          return !state || state.last_result === 'again';
        });
    const ordered = [...newLemmas].sort((a, b) => b.count - a.count || a.lemma.localeCompare(b.lemma));
    const previewCandidates = ordered.slice(0, previewLimit);

    let preview: unknown[] = [];
    let previewDegraded = false;
    const previewUids = previewCandidates
      .map((fact) => fact.wordUid)
      .filter((uid): uid is string => Boolean(uid));
    if (previewUids.length > 0) {
      try {
        const batch = await this.word.batch(previewUids.slice(0, 100));
        const byUid = new Map(batch.items.map((item) => [item.word_id, item]));
        preview = previewCandidates.flatMap((fact) => {
          const ref = fact.wordUid ? byUid.get(fact.wordUid) : undefined;
          if (!ref) {
            return [];
          }
          return [
            {
              word_id: ref.word_id,
              lemma: ref.lemma,
              phonetic_uk: ref.phonetic_uk,
              phonetic_us: ref.phonetic_us,
              pos: ref.pos,
              gloss_zh: ref.gloss_zh,
              occurrences: fact.count,
            },
          ];
        });
      } catch {
        previewDegraded = true;
        preview = [];
      }
    }

    return {
      article_uid: article.article_uid,
      word_count: article.word_count,
      distinct_lemma_count: counts.distinct_lemma_count,
      new_word_count: counts.new_word_count,
      new_word_rate: counts.new_word_rate,
      readability: rate.readability,
      in_comfort_band: rate.in_comfort_band,
      estimated_minutes: estimatedMinutes(article.word_count, this.config.readingWpm),
      preview_limit: previewLimit,
      preview,
      preview_truncated: counts.new_word_count > previewLimit,
      preview_degraded: previewDegraded,
      degraded,
      ...(degraded ? { degraded_reason: 'srs_unavailable', partial_counts: null } : {}),
    };
  }

  /** 实时生词率：跳过缓存（设计稿 §2.7）。 */
  async liveRate(userId: bigint, articleUid: string): Promise<Record<string, unknown>> {
    const article = await this.assertArticle(articleUid);
    const lemmas = this.lemmasOf(article);
    const uids = lemmas.map((fact) => fact.wordUid).filter((uid): uid is string => Boolean(uid));
    const { states, degraded } = await this.loadStates(userId, uids);
    const counts = this.countsFor(lemmas, states, degraded);
    const rate = this.toRateView(counts);
    return {
      article_uid: article.article_uid,
      distinct_lemma_count: counts.distinct_lemma_count,
      new_word_count: counts.new_word_count,
      new_word_rate: counts.new_word_rate,
      readability: rate.readability,
      oov_lemma_count: counts.oov_lemma_count,
      unknown_state_lemma_count: counts.unknown_state_lemma_count,
      failed_lemma_count: counts.failed_lemma_count,
      computed_at: rate.computed_at,
      ...(degraded ? { degraded: true, degraded_reason: 'srs_unavailable' } : { degraded: false }),
    };
  }

  async getCanvas(userId: bigint, articleUid: string): Promise<Record<string, unknown>> {
    const article = await this.assertArticle(articleUid);
    const canvas = await this.repo.getCanvas(userId, article.id);
    return this.canvasPayload(canvas);
  }

  canvasPayload(canvas: CanvasRow | null): Record<string, unknown> {
    if (!canvas) {
      return { canvas_version: 0, annotations: { version: 1, items: [] }, view_state: {}, updated_at: null };
    }
    return {
      canvas_version: canvas.canvas_version,
      annotations: canvas.annotations,
      view_state: canvas.view_state,
      updated_at: canvas.updated_at.toISOString(),
    };
  }
}

export { collectTokens };
