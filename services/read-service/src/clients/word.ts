import type { Config } from '../config.js';
import { downstream } from '../http/errors.js';

/** 词条引用（word-service `WordRef`，契约 §3.1 字段名照抄）。 */
export type WordRef = {
  word_id: string;
  lemma: string;
  phonetic_uk: string | null;
  phonetic_us: string | null;
  pos: string | null;
  gloss_zh: string | null;
};

export type MatchedForm = {
  word_id: string;
  lemma: string;
  hit: 'exact' | 'normalized' | 'form';
  form_type: string | null;
  freq_band: string | null;
  freq_rank: number | null;
  is_lemma: boolean;
};

export type NormalizeResult = {
  form: string;
  best: { word_id: string; lemma: string; hit: 'exact' | 'normalized' | 'form'; form_type: string | null } | null;
  ambiguous: boolean;
  truncated: boolean;
  matched: MatchedForm[];
};

export interface WordPort {
  normalize(form: string): Promise<NormalizeResult>;
  batch(wordIds: string[]): Promise<{ items: WordRef[]; missing: string[] }>;
}

type Envelope<T> = { code: number; message: string; data: T };

function headerValue(config: Config): Record<string, string> {
  return config.serviceToken ? { authorization: `Bearer ${config.serviceToken}` } : {};
}

async function requestJson<T>(url: string, init: RequestInit, timeoutMs: number): Promise<T> {
  let lastError: unknown = null;
  // 设计稿 §2.14：超时重试 1 次。
  for (let attempt = 0; attempt < 2; attempt += 1) {
    try {
      const response = await fetch(url, { ...init, signal: AbortSignal.timeout(timeoutMs) });
      if (response.status >= 500) {
        throw new Error(`upstream 5xx: ${response.status}`);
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
      lastError = error;
      // 4xx 是确定性错误，不重试。
      if (error instanceof Error && error.message.startsWith('upstream 5xx')) {
        continue;
      }
    }
  }
  throw downstream(lastError instanceof Error ? lastError.message : 'word-service unavailable', {
    cause: lastError instanceof Error ? lastError.name : undefined,
  });
}

export class HttpWordClient implements WordPort {
  constructor(private readonly config: Config) {}

  async normalize(form: string): Promise<NormalizeResult> {
    return requestJson<NormalizeResult>(
      `${this.config.wordServiceUrl}/internal/words/normalize`,
      {
        method: 'POST',
        headers: { 'content-type': 'application/json', ...headerValue(this.config) },
        body: JSON.stringify({ form }),
      },
      this.config.wordTimeoutMs,
    );
  }

  async batch(wordIds: string[]): Promise<{ items: WordRef[]; missing: string[] }> {
    return requestJson<{ items: WordRef[]; missing: string[] }>(
      `${this.config.wordServiceUrl}/internal/words/batch`,
      {
        method: 'POST',
        headers: { 'content-type': 'application/json', ...headerValue(this.config) },
        body: JSON.stringify({ word_ids: wordIds }),
      },
      this.config.wordTimeoutMs,
    );
  }
}
