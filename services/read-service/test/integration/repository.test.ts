import { readFileSync } from 'node:fs';
import { Client, Pool } from 'pg';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { createDb } from '../../src/query/db.js';
import { KyselyReadRepository } from '../../src/query/kysely-repository.js';

/**
 * 真库用例（设计稿 §5 验收 8）：默认跳过，设 READ_TEST_DATABASE_URL 才跑。
 *
 *   READ_TEST_DATABASE_URL=postgresql://svc_read:***@127.0.0.1:5432/svc_read npm test
 *
 * 做法：连上 READ_TEST_DATABASE_URL 指向的库，建一个**一次性数据库** `read_it_test`，
 * 在里面回放 db/baseline/05-svc_read.sql + 少量样本行，跑完 DROP DATABASE —— 不碰真实表。
 * 该连接需要有建库权限（本机/CI 用超管或临时集群均可）。
 */
const databaseUrl = process.env.READ_TEST_DATABASE_URL;
const TEST_DB = 'read_it_test';

const BASELINE = readFileSync(new URL('../../../../db/baseline/05-svc_read.sql', import.meta.url), 'utf8');

function baselineSql(): string {
  // baseline 是 pg_dump 产物，带 ALTER ... OWNER TO svc_read；临时库里用不到
  return BASELINE.split('\n')
    .filter((line) => !/OWNER TO svc_read/.test(line))
    .join('\n');
}

const SEED = [
  `INSERT INTO articles
     (article_uid, title, body_json, word_count, level, source, author, license)
   VALUES
     ('a_000001', 'The Dog and Its Shadow', '{"version":1,"paragraphs":[]}', 120, 'easy', 'builtin', 'Aesop', 'public-domain-us'),
     ('a_000002', 'Hard Readings', '{"version":1,"paragraphs":[]}', 800, 'hard', 'builtin', NULL, NULL)`,
];

describe.skipIf(!databaseUrl)('KyselyReadRepository（真库）', () => {
  let admin: Pool;
  let pool: Pool;
  let repo: KyselyReadRepository;
  let easyArticleId: string;

  beforeAll(async () => {
    admin = new Pool({ connectionString: databaseUrl, max: 1 });
    await admin.query(`DROP DATABASE IF EXISTS ${TEST_DB} WITH (FORCE)`);
    await admin.query(`CREATE DATABASE ${TEST_DB}`);

    const url = new URL(databaseUrl as string);
    url.pathname = `/${TEST_DB}`;
    const testUrl = url.toString();

    // baseline 会把 search_path 设成 ''（pg_dump 产物），用一次性 client 回放，
    // 避免污染后面连接池的会话状态
    const setup = new Client({ connectionString: testUrl });
    await setup.connect();
    await setup.query(baselineSql());
    await setup.end();

    pool = new Pool({ connectionString: testUrl, max: 2 });
    for (const statement of SEED) {
      await pool.query(statement);
    }
    const seeded = await pool.query(`SELECT id FROM articles WHERE article_uid = 'a_000001'`);
    easyArticleId = seeded.rows[0].id;
    repo = new KyselyReadRepository(createDb(pool));
  });

  afterAll(async () => {
    await pool?.end();
    await admin.query(`DROP DATABASE IF EXISTS ${TEST_DB} WITH (FORCE)`);
    await admin.end();
  });

  it('ping 不抛错', async () => {
    await expect(repo.ping()).resolves.toBeUndefined();
  });

  it('listArticles 按 level 过滤，bigint 以字符串返回', async () => {
    const easy = await repo.listArticles(['easy']);
    expect(easy.map((row) => row.article_uid)).toEqual(['a_000001']);
    expect(typeof easy[0].id).toBe('string');
    expect(easy[0].created_at).toBeInstanceOf(Date);
    expect(await repo.listArticles(['hard'])).toHaveLength(1);
    expect(await repo.listArticles([])).toHaveLength(2);
  });

  it('findArticle 命中与未命中', async () => {
    const found = await repo.findArticle('a_000001');
    expect(found?.title).toBe('The Dog and Its Shadow');
    expect(found?.author).toBe('Aesop');
    expect(await repo.findArticle('a_999999')).toBeNull();
  });

  it('画布：0 → 1 → 2，过期 base_version 返回服务端最新行', async () => {
    expect(await repo.getCanvas(42n, easyArticleId)).toBeNull();

    const created = await repo.saveCanvas({
      userId: 42n,
      articleId: easyArticleId,
      baseVersion: 0,
      annotations: { version: 1, items: [] },
      viewState: { theme: 'paper' },
    });
    expect(created).toMatchObject({ conflict: false, row: { canvas_version: 1 } });

    const updated = await repo.saveCanvas({
      userId: 42n,
      articleId: easyArticleId,
      baseVersion: 1,
      annotations: {
        version: 1,
        items: [
          { id: 'h1', type: 'highlight', color: 'yellow', range: { para_idx: 0, sentence_idx: 0, char_start: 0, char_end: 5 } },
        ],
      },
      viewState: { theme: 'sepia' },
    });
    expect(updated).toMatchObject({ conflict: false, row: { canvas_version: 2 } });

    const stale = await repo.saveCanvas({
      userId: 42n,
      articleId: easyArticleId,
      baseVersion: 1,
      annotations: { version: 1, items: [] },
      viewState: {},
    });
    expect(stale.conflict).toBe(true);
    expect(stale.conflict && stale.row?.canvas_version).toBe(2);

    const canvas = await repo.getCanvas(42n, easyArticleId);
    expect(canvas?.canvas_version).toBe(2);
    expect(canvas?.view_state).toEqual({ theme: 'sepia' });
  });

  it('canvasArticleIds 只返回该用户的画布文章', async () => {
    expect((await repo.canvasArticleIds(42n)).has(easyArticleId)).toBe(true);
    expect((await repo.canvasArticleIds(43n)).size).toBe(0);
  });

  it('同一用户同一文章只允许一条画布（唯一键兜底）', async () => {
    await expect(
      pool.query(
        `INSERT INTO user_article_canvases (user_id, article_id, canvas_version)
         VALUES ($1, $2, 3)`,
        ['42', easyArticleId],
      ),
    ).rejects.toMatchObject({ code: '23505' });
  });
});
