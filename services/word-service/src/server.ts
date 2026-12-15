import { buildApp } from './app.js';
import { loadConfig } from './config.js';
import { createJwksVerifier } from './http/auth.js';
import { createDb, createPool } from './query/db.js';
import { KyselyWordRepository } from './query/kysely-repository.js';

async function main(): Promise<void> {
  const config = loadConfig();
  if (!config.jwksUrl) {
    throw new Error('AUTH_JWKS_URL is required to verify tokens');
  }

  const pool = createPool(config);
  const { app } = await buildApp({
    config,
    repo: new KyselyWordRepository(createDb(pool)),
    verifier: createJwksVerifier({
      jwksUrl: config.jwksUrl,
      issuer: config.jwtIssuer,
      audience: config.jwtAudience,
    }),
  });

  const shutdown = async (signal: string): Promise<void> => {
    app.log.info({ signal }, 'shutting down');
    try {
      await app.close();
      await pool.end();
      process.exit(0);
    } catch (err) {
      app.log.error({ err }, 'shutdown failed');
      process.exit(1);
    }
  };
  process.on('SIGTERM', () => void shutdown('SIGTERM'));
  process.on('SIGINT', () => void shutdown('SIGINT'));

  await app.listen({ port: config.port, host: config.host });
  app.log.info({ port: config.port, host: config.host }, 'word-service listening');
}

main().catch((err: unknown) => {
  console.error(err);
  process.exit(1);
});
