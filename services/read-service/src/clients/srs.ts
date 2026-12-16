import type { Config } from '../config.js';
import { downstream } from '../http/errors.js';
import type { StateEntry, StatesView } from '../domain/rate.js';
import type { ServiceTokenSource } from './service-token.js';

/** srs v2 的 word_id 已是 word_uid；旧数字形态仍归一化为 w_00000042。 */
export function toWordUid(wordId: number | string): string {
  if (typeof wordId === 'string' && /^w_\d+$/.test(wordId)) {
    return wordId;
  }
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
  /** 用 read-service 的 service token 取用户状态；失败由服务层降级为全空。 */
  statesBatch(userId: bigint, wordUids: string[]): Promise<StatesView>;
  /** 用 read-service 的 service token 调 srs 内部生词本接口；只传数值用户 ID。 */
  addNotebook(userId: bigint, wordUid: string): Promise<void>;
}

/** srs states/batch 的入参上限（服务端约定 2000）。 */
const STATES_CHUNK = 2000;

export class HttpSrsClient implements SrsPort {
  constructor(
    private readonly config: Config,
    private readonly tokens: ServiceTokenSource,
  ) {}

  private async serviceAuthorization(): Promise<string> {
    try {
      return `Bearer ${await this.tokens.getToken()}`;
    } catch (error) {
      throw downstream('auth-service service token unavailable', {
        cause: error instanceof Error ? error.message : undefined,
      });
    }
  }

  async statesBatch(userId: bigint, wordUids: string[]): Promise<StatesView> {
    const view: StatesView = new Map();
    const unique = [...new Set(wordUids)];
    for (let offset = 0; offset < unique.length; offset += STATES_CHUNK) {
      const chunk = unique.slice(offset, offset + STATES_CHUNK);
      const authorization = await this.serviceAuthorization();
      // user_id 在 srs 契约里是 JSON number；直接拼数字避免 bigint 经字符串化变成字符串。
      const body = `{"user_id":${userId.toString()},"word_ids":${JSON.stringify(chunk)}}`;
      const data = await this.post<{ states: Array<{ word_id: number | string; last_result?: unknown }> }>(
        '/srs/internal/states/batch',
        body,
        authorization,
      );
      for (const state of data.states ?? []) {
        view.set(toWordUid(state.word_id), { last_result: toLastResult(state.last_result) });
      }
    }
    return view;
  }

  async addNotebook(userId: bigint, wordUid: string): Promise<void> {
    const authorization = await this.serviceAuthorization();
    // srs 内部契约要求 user_id 是 JSON number；不能用 JSON.stringify(bigint)。
    const body = `{"user_id":${userId.toString()},"word_id":${JSON.stringify(wordUid)},"source":"reading"}`;
    await this.post('/srs/internal/notebook/add', body, authorization);
  }

  private async post<T = unknown>(path: string, body: unknown, authorization: string): Promise<T> {
    const response = await fetch(`${this.config.srsServiceUrl}${path}`, {
      method: 'POST',
      headers: { 'content-type': 'application/json', authorization },
      body: typeof body === 'string' ? body : JSON.stringify(body),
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