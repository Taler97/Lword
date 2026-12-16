import type { Config } from '../config.js';

/** 调 auth-service 换 service token；token 有缓存，避免每个下游请求都重新签发。 */
export interface ServiceTokenSource {
  getToken(): Promise<string>;
}

type TokenData = {
  access_token?: unknown;
  token_type?: unknown;
  expires_in?: unknown;
  scope?: unknown;
};

type ServiceTokenOptions = {
  authServiceUrl: string;
  clientId: string | null;
  clientSecret: string | null;
  fetchImpl?: typeof fetch;
  now?: () => number;
};

export class ServiceTokenProvider implements ServiceTokenSource {
  private cached: { token: string; refreshAt: number } | null = null;
  private inFlight: Promise<string> | null = null;
  private readonly fetchImpl: typeof fetch;
  private readonly now: () => number;

  constructor(private readonly options: ServiceTokenOptions) {
    this.fetchImpl = options.fetchImpl ?? fetch;
    this.now = options.now ?? Date.now;
  }

  async getToken(): Promise<string> {
    const cached = this.cached;
    if (cached && this.now() < cached.refreshAt) {
      return cached.token;
    }
    if (this.inFlight) {
      return this.inFlight;
    }
    const pending = this.fetchToken().finally(() => {
      if (this.inFlight === pending) {
        this.inFlight = null;
      }
    });
    this.inFlight = pending;
    return pending;
  }

  private async fetchToken(): Promise<string> {
    const { authServiceUrl, clientId, clientSecret } = this.options;
    if (!clientId || !clientSecret) {
      throw new Error('read-service service client credentials are not configured');
    }
    const url = `${authServiceUrl.replace(/\/+$/, '')}/auth/service-token`;
    let response: Response;
    try {
      response = await this.fetchImpl(url, {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify({ client_id: clientId, client_secret: clientSecret }),
        signal: AbortSignal.timeout(3000),
      });
    } catch {
      throw new Error('auth-service token request failed');
    }
    if (!response.ok) {
      throw new Error(`auth-service token request returned HTTP ${response.status}`);
    }
    let body: { code?: unknown; data?: TokenData };
    try {
      body = (await response.json()) as { code?: unknown; data?: TokenData };
    } catch {
      throw new Error('auth-service token response is not valid JSON');
    }
    if (body.code !== 0 || !body.data) {
      throw new Error('auth-service token response has a non-zero code');
    }
    const { access_token, expires_in } = body.data;
    if (
      typeof access_token !== 'string' ||
      access_token.length === 0 ||
      typeof expires_in !== 'number' ||
      !Number.isFinite(expires_in) ||
      expires_in <= 0
    ) {
      throw new Error('auth-service token response is missing access_token or expires_in');
    }
    const lifetimeMs = expires_in * 1000;
    const refreshMargin = Math.min(30_000, Math.floor(lifetimeMs / 10));
    this.cached = { token: access_token, refreshAt: this.now() + lifetimeMs - refreshMargin };
    return access_token;
  }
}

export function serviceTokenProvider(config: Config): ServiceTokenSource {
  return new ServiceTokenProvider({
    authServiceUrl: config.authServiceUrl,
    clientId: config.serviceClientId,
    clientSecret: config.serviceClientSecret,
  });
}