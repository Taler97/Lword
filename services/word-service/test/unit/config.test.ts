import { describe, expect, it } from 'vitest';
import { loadConfig } from '../../src/config.js';

const BASE = {
  DATABASE_URL: 'postgresql://svc_word:***@127.0.0.1:5432/svc_word',
};

describe('loadConfig', () => {
  it('缺 DATABASE_URL 直接失败', () => {
    expect(() => loadConfig({})).toThrowError(/DATABASE_URL/);
  });

  it('默认值符合设计稿 §3.2', () => {
    const config = loadConfig({ ...BASE });
    expect(config.port).toBe(3002);
    expect(config.host).toBe('0.0.0.0');
    expect(config.jwksUrl).toBeNull();
    expect(config.jwtIssuer).toBe('auth-service');
    expect(config.jwtAudience).toBe('retain-the-word');
    expect(config.databasePoolMax).toBe(10);
    expect(config.dbStatementTimeoutMs).toBe(2000);
    expect(config.requestTimeoutMs).toBe(3000);
    expect(config.cacheMax).toBe(2000);
    expect(config.cacheTtlMs).toBe(300_000);
    expect(config.rateLimitRps).toBe(60);
    expect(config.concurrencyMax).toBe(200);
  });

  it('字符串型环境变量按数字解析', () => {
    const config = loadConfig({ ...BASE, PORT: '8080', CACHE_TTL_S: '60', RATE_LIMIT_RPS: '0' });
    expect(config.port).toBe(8080);
    expect(config.cacheTtlMs).toBe(60_000);
    expect(config.rateLimitRps).toBe(0);
  });

  it('非法端口 / 负数超时被拒绝', () => {
    expect(() => loadConfig({ ...BASE, PORT: '70000' })).toThrowError();
    expect(() => loadConfig({ ...BASE, DB_STATEMENT_TIMEOUT_MS: '-1' })).toThrowError();
  });
});
