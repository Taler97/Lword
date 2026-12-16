import type { Config } from '../../src/config.js';

export function testConfig(overrides: Partial<Config> = {}): Config {
  return {
    port: 0,
    host: '127.0.0.1',
    databaseUrl: 'postgresql://svc_word:***@127.0.0.1:5432/svc_word',
    jwksUrl: null,
    jwtIssuer: 'auth-service',
    jwtAudience: 'retain-the-word',
    databasePoolMax: 2,
    dbStatementTimeoutMs: 1000,
    requestTimeoutMs: 3000,
    cacheMax: 100,
    cacheTtlMs: 60_000,
    rateLimitRps: 0,
    concurrencyMax: 0,
    logLevel: 'error',
    ...overrides,
  };
}
