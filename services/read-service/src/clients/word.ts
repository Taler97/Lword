import type { Config } from '../config.js';
import { AppError, downstream } from '../http/errors.js';
import type { ServiceTokenSource } from './service-token.js';

/** 词条引用（word-service `WordRef`，契约 §3.1 字段名照抄）。 */
export type WordRef = {
  word_id: string;
  lemma: string;
  phonetic_uk: string | null;
  phonetic_us: string | null;
  pos: string | null;
  gloss_zh: string | null;
};

export type WordHit = 'lemma' | 'form';

export type MatchedForm = {
  word_id: string;
  lemma: string;
  hit: WordHit;
  form_type: string | null;
  freq_band: string | null;
  freq_rank: number | null;
  is_lemma: boolean;
};

export type NormalizeResult = {
  form: string;
  best: { word_id: string; lemma: string; hit: WordHit; form_type: string | null } | null;
  ambiguous: boolean;
  truncated: boolean;
  matched: MatchedForm[];
};

export interface WordPort {
  normalize(form: string): Promise<NormalizeResult>;
  batch(wordIds: string[]): Promise<{ items: WordRef[]; missing: string[] }>;
}

type Envelope<T> = { code: number; message: string; data: T };

async function requestJson<T>(url: string, init: RequestInit, timeoutMs: number): Promise<T> {
  let lastError: unknown = null;
  // 设计稿 §2.14：超时/5xx 重试 1 次；4xx 与业务错误不重试。
  for (let attempt = 0; attempt < 2; attempt += 1) {
    try {
      const response = await fetch(url, { ...init, signal: AbortSignal.timeout(timeoutMs) });
      if (response.status >= 500) {
        lastError = new Error(`word-service responded ${response.status}`);
        continue;
      }
      if (!response.ok) {
        throw downstream(`word-service responded ${response.status}`, { status: response.status });
      }
      const body = (await response.json()) as Envelope<T>;
      if (body.code !== 0) {
        throw downstream(`word-service error ${body.code}: ${body.message}`, { code: body.code });
      }
      return body.data;
    } catch (error) {
      if (error instanceof AppError) {
        throw error;
      }
      lastError = error;
    }
  }
  throw downstream(lastError instanceof Error ? lastError.message : 'word-service unavailable', {
    cause: lastError instanceof Error ? lastError.name : undefined,
  });
}

export class HttpWordClient implements WordPort {
  constructor(
    private readonly config: Config,
    private readonly tokens: ServiceTokenSource,
  ) {}

  private async authorization(): Promise<string> {
    try {
      return `Bearer ${await this.tokens.getToken()}`;
    } catch (error) {
      throw downstream('auth-service service token unavailable', {
        cause: error instanceof Error ? error.message : undefined,
      });
    }
  }

  async normalize(form: string): Promise<NormalizeResult> {
    const authorization = await this.authorization();
    return requestJson<NormalizeResult>(
      `${this.config.wordServiceUrl}/words/internal/normalize?form=${encodeURIComponent(form)}`,
      { method: 'GET', headers: { authorization } },
      this.config.wordTimeoutMs,
    );
  }

  async batch(wordIds: string[]): Promise<{ items: WordRef[]; missing: string[] }> {
    const authorization = await this.authorization();
    return requestJson<{ items: WordRef[]; missing: string[] }>(
      `${this.config.wordServiceUrl}/words/internal/batch`,
      {
        method: 'POST',
        headers: { 'content-type': 'application/json', authorization },
        body: JSON.stringify({ word_ids: wordIds }),
      },
      this.config.wordTimeoutMs,
    );
  }
}