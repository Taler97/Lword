import { z } from 'zod';

const EnvSchema = z.object({
  PORT: z.coerce.number().int().min(1).max(65535).default(3003),
  HOST: z.string().min(1).default('0.0.0.0'),
  DATABASE_URL: z.string().min(1),
  AUTH_JWKS_URL: z.string().url().optional(),
  JWT_ISSUER: z.string().min(1).default('auth-service'),
  JWT_AUDIENCE: z.string().min(1).default('retain-the-word'),
  WORD_SERVICE_URL: z.string().url().default('http://127.0.0.1:3002'),
  SRS_SERVICE_URL: z.string().url().default('http://127.0.0.1:8003'),
  /** 用 auth-service 的 client-credentials 换 service token；不要静态预签发 token。 */
  AUTH_SERVICE_URL: z.string().url().default('http://127.0.0.1:8001'),
  SERVICE_CLIENT_ID: z.string().min(1).optional(),
  SERVICE_CLIENT_SECRET: z.string().min(1).optional(),
  WORD_TIMEOUT_MS: z.coerce.number().int().min(100).default(2000),
  SRS_TIMEOUT_MS: z.coerce.number().int().min(100).default(3000),
  /** 语法拆分固定绑定 qwen3.8-flash（见 domain/grammar-version.ts），模型 ID 不走环境变量。 */
  GRAMMAR_LLM_BASE_URL: z.string().url().default(
    'https://cn-beijing.maas.qianwenaiapi.com/compatible-mode/v1',
  ),
  GRAMMAR_LLM_API_KEY: z.string().min(1).optional(),
  GRAMMAR_LLM_TIMEOUT_MS: z.coerce.number().int().min(100).max(23_000).default(20_000),
  READING_WPM: z.coerce.number().int().min(50).max(400).default(130),
  RATE_CACHE_TTL_MS: z.coerce.number().int().min(0).default(60_000),
  DATABASE_POOL_MAX: z.coerce.number().int().min(1).max(50).default(10),
  DB_STATEMENT_TIMEOUT_MS: z.coerce.number().int().min(50).default(2000),
  REQUEST_TIMEOUT_MS: z.coerce.number().int().min(100).default(5000),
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
  wordServiceUrl: string;
  srsServiceUrl: string;
  authServiceUrl: string;
  serviceClientId: string | null;
  serviceClientSecret: string | null;
  wordTimeoutMs: number;
  srsTimeoutMs: number;
  grammarLlmBaseUrl: string;
  grammarLlmApiKey: string | null;
  grammarLlmTimeoutMs: number;
  readingWpm: number;
  rateCacheTtlMs: number;
  databasePoolMax: number;
  dbStatementTimeoutMs: number;
  requestTimeoutMs: number;
  rateLimitRps: number;
  concurrencyMax: number;
  logLevel: 'fatal' | 'error' | 'warn' | 'info' | 'debug' | 'trace';
};

/** 缺 DATABASE_URL 或格式不合法直接抛：带病启动比不启动更难排查。 */
export function loadConfig(env: NodeJS.ProcessEnv = process.env): Config {
  const parsed = EnvSchema.safeParse(env);
  if (!parsed.success) {
    const detail = parsed.error.issues
      .map((issue) => `${issue.path.join('.') || '(root)'}: ${issue.message}`)
      .join('; ');
    throw new Error(`read-service 配置不合法: ${detail}`);
  }
  const e = parsed.data;
  return {
    port: e.PORT,
    host: e.HOST,
    databaseUrl: e.DATABASE_URL,
    jwksUrl: e.AUTH_JWKS_URL ?? null,
    jwtIssuer: e.JWT_ISSUER,
    jwtAudience: e.JWT_AUDIENCE,
    wordServiceUrl: e.WORD_SERVICE_URL,
    srsServiceUrl: e.SRS_SERVICE_URL,
    authServiceUrl: e.AUTH_SERVICE_URL,
    serviceClientId: e.SERVICE_CLIENT_ID ?? null,
    serviceClientSecret: e.SERVICE_CLIENT_SECRET ?? null,
    wordTimeoutMs: e.WORD_TIMEOUT_MS,
    srsTimeoutMs: e.SRS_TIMEOUT_MS,
    grammarLlmBaseUrl: e.GRAMMAR_LLM_BASE_URL,
    grammarLlmApiKey: e.GRAMMAR_LLM_API_KEY ?? null,
    grammarLlmTimeoutMs: e.GRAMMAR_LLM_TIMEOUT_MS,
    readingWpm: e.READING_WPM,
    rateCacheTtlMs: e.RATE_CACHE_TTL_MS,
    databasePoolMax: e.DATABASE_POOL_MAX,
    dbStatementTimeoutMs: e.DB_STATEMENT_TIMEOUT_MS,
    requestTimeoutMs: e.REQUEST_TIMEOUT_MS,
    rateLimitRps: e.RATE_LIMIT_RPS,
    concurrencyMax: e.CONCURRENCY_MAX,
    logLevel: e.LOG_LEVEL,
  };
}
