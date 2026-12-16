import { z } from 'zod';

const EnvSchema = z.object({
  PORT: z.coerce.number().int().min(1).max(65535).default(3002),
  HOST: z.string().min(1).default('0.0.0.0'),
  DATABASE_URL: z.string().min(1),
  AUTH_JWKS_URL: z.string().url().optional(),
  JWT_ISSUER: z.string().min(1).default('auth-service'),
  JWT_AUDIENCE: z.string().min(1).default('retain-the-word'),
  DATABASE_POOL_MAX: z.coerce.number().int().min(1).max(50).default(10),
  DB_STATEMENT_TIMEOUT_MS: z.coerce.number().int().min(50).default(2000),
  REQUEST_TIMEOUT_MS: z.coerce.number().int().min(100).default(3000),
  CACHE_MAX: z.coerce.number().int().min(0).default(2000),
  CACHE_TTL_S: z.coerce.number().int().min(0).default(300),
  RATE_LIMIT_RPS: z.coerce.number().int().min(0).default(60),
  CONCURRENCY_MAX: z.coerce.number().int().min(0).default(200),
  LOG_LEVEL: z.enum(['fatal', 'error', 'warn', 'info', 'debug', 'trace']).default('info'),
});

export type Config = {
  port: number;
  host: string;
  databaseUrl: string;
  jwksUrl: string | null;
  jwtIssuer: string;
  jwtAudience: string;
  databasePoolMax: number;
  dbStatementTimeoutMs: number;
  requestTimeoutMs: number;
  cacheMax: number;
  cacheTtlMs: number;
  rateLimitRps: number;
  concurrencyMax: number;
  logLevel: 'fatal' | 'error' | 'warn' | 'info' | 'debug' | 'trace';
};

/**
 * 从环境变量读配置。缺少 DATABASE_URL 或格式不合法时直接抛出：
 * 服务带病启动比不启动更难排查。
 */
export function loadConfig(env: NodeJS.ProcessEnv = process.env): Config {
  const parsed = EnvSchema.safeParse(env);
  if (!parsed.success) {
    const detail = parsed.error.issues
      .map((issue) => `${issue.path.join('.') || '(root)'}: ${issue.message}`)
      .join('; ');
    throw new Error(`word-service 配置不合法: ${detail}`);
  }
  const e = parsed.data;
  return {
    port: e.PORT,
    host: e.HOST,
    databaseUrl: e.DATABASE_URL,
    jwksUrl: e.AUTH_JWKS_URL ?? null,
    jwtIssuer: e.JWT_ISSUER,
    jwtAudience: e.JWT_AUDIENCE,
    databasePoolMax: e.DATABASE_POOL_MAX,
    dbStatementTimeoutMs: e.DB_STATEMENT_TIMEOUT_MS,
    requestTimeoutMs: e.REQUEST_TIMEOUT_MS,
    cacheMax: e.CACHE_MAX,
    cacheTtlMs: e.CACHE_TTL_S * 1000,
    rateLimitRps: e.RATE_LIMIT_RPS,
    concurrencyMax: e.CONCURRENCY_MAX,
    logLevel: e.LOG_LEVEL,
  };
}
