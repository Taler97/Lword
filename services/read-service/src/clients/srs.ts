import type { Config } from '../config.js';
import { downstream } from '../http/errors.js';
import type { StateEntry, StatesView } from '../domain/rate.js';

/** srs 的 word_id 是 bigint（内部），read 侧 key 一律用 word_uid。 */
export function toWordUid(wordId: number | string): string {
  const numeric = typeof wordId === 'string' ? Number.parseInt(wordId, 10) : wordId;
  if (!Number.isFinite(numeric)) {
    return String(wordId);
  }
  return `w_${String(numeric).padStart(8, '0')}`;
}

const RESULT_NAMES: Record<number, StateEntry['last_result']> = {
  1: 'again',
  2: 'hard',
  3: 'good',
  4: 'easy',
};

function toLastResult(value: unknown): StateEntry['last_result'] {
  if (typeof value === 'number') {
    return RESULT_NAMES[value] ?? null;
  }
  if (value === 'again' || value === 'hard' || value === 'good' || value === 'easy') {
    return value;
  }
  return null;
}

export interface SrsPort {
  /** 取用户在一批 word_uid 上的状态视图；读不到 = 抛错，由路由降级。 */
  statesBatch(userId: bigint, wordUids: string[]): Promise<StatesView>;
  /** 加入生词本：串行调用，失败由路由收集。 */
  addNotebook(userId: bigint, wordUid: string): Promise<void>;
}

/** srs states/batch 的入参上限（服务端约定 2000）。 */
const STATES_CHUNK = 2000;

export class HttpSrsClient implements SrsPort {
  constructor(private readonly config: Config) {}

  private headers(): Record<string, string> {
    const headers: Record<string, string> = { 'content-type': 'application/json' };
    // 过渡接口：srs 的 /srs/internal/* 认 X-Internal-Token（见 srs-service README §8）。
    if (this.config.srsInternalToken) {
      headers['x-internal-token'] = this.config.srsInternalToken;
    }
    if (this.config.serviceToken) {
      headers.authorization = `Bearer ${this.config.serviceToken}`;
    }
    return headers;
  }

  async statesBatch(userId: bigint, wordUids: string[]): Promise<StatesView> {
    const view: StatesView = new Map();
    const unique = [...new Set(wordUids)];
    for (let offset = 0; offset < unique.length; offset += STATES_CHUNK) {
      const chunk = unique.slice(offset, offset + STATES_CHUNK);
      const data = await this.post<{ states: Array<{ word_id: number | string; last_result?: unknown }> }>(
        '/srs/internal/states/batch',
        { user_id: String(userId), word_ids: chunk },
      );
      for (const state of data.states ?? []) {
        view.set(toWordUid(state.word_id), { last_result: toLastResult(state.last_result) });
      }
    }
    return view;
  }

  async addNotebook(userId: bigint, wordUid: string): Promise<void> {
    await this.post('/srs/notebook/add', { word_id: wordUid, source: 'reading' }, { 'x-user-id': String(userId) });
  }

  private async post<T = unknown>(path: string, body: unknown, extraHeaders: Record<string, string> = {}): Promise<T> {
    const response = await fetch(`${this.config.srsServiceUrl}${path}`, {
      method: 'POST',
      headers: { ...this.headers(), ...extraHeaders },
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(this.config.srsTimeoutMs),
    });
    if (!response.ok) {
      throw downstream(`srs-service responded ${response.status}`, { path, status: response.status });
    }
    const payload = (await response.json()) as { code?: number; data?: T };
    if (payload.code !== undefined && payload.code !== 0) {
      throw downstream(`srs-service error ${payload.code}`, { path });
    }
    return (payload.data ?? (payload as unknown)) as T;
  }
}
