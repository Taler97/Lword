import { buildApp, verifierFromConfig } from './app.js';
import { loadConfig } from './config.js';
import { createDb, createPool } from './query/db.js';
import { KyselyReadRepository } from './query/kysely-repository.js';
import { KyselyGrammarRepository } from './query/grammar-repository.js';

async function main(): Promise<void> {
  const config = loadConfig();
  const pool = createPool(config);
  const db = createDb(pool);
  const repo = new KyselyReadRepository(db);
  const grammarRepo = new KyselyGrammarRepository(db);
  const app = buildApp({ config, repo, grammarRepo, verifier: verifierFromConfig(config) });

  const shutdown = async (signal: string): Promise<void> => {
    app.log.info({ signal }, 'shutting down');
    await app.close();
    await db.destroy();
    process.exit(0);
  };
  process.on('SIGINT', () => void shutdown('SIGINT'));
  process.on('SIGTERM', () => void shutdown('SIGTERM'));

  await app.listen({ port: config.port, host: config.host });
}

main().catch((error: unknown) => {
  // 启动失败没有 logger 可依赖，直接打到 stderr（内容不含凭据）。
  process.stderr.write(`${error instanceof Error ? error.message : String(error)}\n`);
  process.exit(1);
});
