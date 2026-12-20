import { readFileSync } from 'node:fs';
import { Pool } from 'pg';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { createDb } from '../../src/query/db.js';
import { KyselyWordRepository } from '../../src/query/kysely-repository.js';

/**
 * 真库用例（设计稿 §6 验收 6）：默认跳过，设 WORD_TEST_DATABASE_URL 才跑。
 *
 *   WORD_TEST_DATABASE_URL=postgresql://svc_word:***@127.0.0.1:5432/svc_word npm test
 *
 * 做法：把 db/baseline/02-svc_word.sql 的 public. 前缀换成临时 schema `word_it`，
 * 在临时 schema 里建同结构四表 + 少量样本行，跑完 DROP SCHEMA —— 不碰任何真实表。
 */
const databaseUrl = process.env.WORD_TEST_DATABASE_URL;
const SCHEMA = 'word_it';

const BASELINE = readFileSync(new URL('../../../../db/baseline/02-svc_word.sql', import.meta.url), 'utf8');

function schemaSql(): string {
  return BASELINE.split('\n')
    .filter((line) => !line.includes("set_config('search_path'"))
    // baseline 带 ALTER ... OWNER TO svc_word（pg_dump 产物），临时 schema 里不需要也 SET ROLE 不了
    .filter((line) => !/OWNER TO svc_word/.test(line))
    .join('\n')
    .replaceAll('public.', `${SCHEMA}.`);
}

const SEED = [
  `INSERT INTO ${SCHEMA}.morphemes (id, morpheme_uid, text, kind, meaning_zh, origin, source)
   VALUES (1, 'm_000123', 'cord', 'root', '心', 'latin', 'manual')`,
  `INSERT INTO ${SCHEMA}.words
     (id, word_uid, lemma, phonetic_uk, freq_rank, freq_band, tags, senses, forms, form_index, root_id, root_status, root_segments, source)
   VALUES
     (42, 'w_00000042', 'record', '/ˈrekɔːd/', 812, 1, '{cet4,gk}',
      '[{"no":1,"kind":"sense","pos":"n.","pos_source":"explicit","zh":"记录；档案"},{"no":2,"kind":"sense","pos":"v.","pos_source":"explicit","zh":"记录；录音"}]',
      '[{"form":"record","lemma":true},{"form":"records","type":"plural"}]',
      '{record,records}', 1, 'done', '["re","cord"]', 'ecdict'),
     (91, 'w_00000091', 'chronicle', '/ˈkrɒnɪkl/', 2100, 2, '{}',
      '[{"no":1,"pos":"n.","zh":"编年史"}]', '[{"form":"chronicle","lemma":true}]', '{chronicle}', NULL, 'pending', NULL, 'ecdict'),
     (401, 'w_00000401', 'recorder', NULL, 3000, 2, '{}',
      '[{"no":1,"pos":"n.","zh":"录音机"}]', '[{"form":"recorder","lemma":true}]', '{recorder}', NULL, 'pending', NULL, 'ecdict'),
     (1234, 'w_00001234', 'see', NULL, 120, 1, '{}',
      '[{"no":1,"pos":"v.","zh":"看见"}]',
      '[{"form":"see","lemma":true},{"form":"saw","type":"past"},{"form":"seen","type":"past"}]',
      '{see,saw,seen}', NULL, 'pending', NULL, 'ecdict'),
     (5678, 'w_00005678', 'saw', NULL, 4100, 2, '{}',
      '[{"no":1,"pos":"n.","zh":"锯子"}]', '[{"form":"saw","lemma":true}]', '{saw}', NULL, 'pending', NULL, 'ecdict'),
     (999, 'w_00000999', 'derive', NULL, 900, 1, '{}',
      '[{"no":1,"pos":"v.","zh":"derive"}]', '[{"form":"derive","lemma":true}]', '{derive}', NULL, 'pending', NULL, 'ecdict')`,
  `INSERT INTO ${SCHEMA}.word_examples (id, word_id, sense_no, sentence_en, sentence_zh, source, is_pair)
   VALUES
     (9001, 42, 1, 'He keeps a record of every sale.', '他把每笔销售都记录下来。', 'wordnet', false),
     (9100, 42, NULL, 'Records show the trend clearly.', '记录清楚地显示了趋势。', 'tatoeba', false),
     (9002, 42, 1, 'The record was broken again.', NULL, 'wordnet', false)`,
  `INSERT INTO ${SCHEMA}.words (id, word_uid, lemma, freq_band, source, deleted_at)
   VALUES (4096, 'w_00004096', 'nullband', NULL, 'ecdict', NULL),
          (4097, 'w_00004097', 'deletedband', 3, 'ecdict', '2026-01-01T00:00:00Z')`,
  `INSERT INTO ${SCHEMA}.word_relations
     (id, word_id, related_word_id, relation_type, diff_tag, diff_note, weight, source, confidence, audit_status)
   VALUES
     (1, 42, 91, 'synonym', '语域', '更书面', 80, 'manual', 0.91, 'approved'),
     (2, 42, 401, 'lookalike', '词形', NULL, 60, 'manual', NULL, 'approved'),
     (3, 42, 999, 'antonym', '语义', '被驳回的行不该出现', 10, 'manual', 0.50, 'rejected'),
     (4, 42, 1234, 'antonym', '语义', '反义', 70, 'manual', 0.77, 'approved')`,
];

describe.skipIf(!databaseUrl)('KyselyWordRepository（真库）', () => {
  let pool: Pool;
  let repo: KyselyWordRepository;

  beforeAll(async () => {
    pool = new Pool({
      connectionString: databaseUrl,
      max: 2,
      options: `-c search_path=${SCHEMA}`,
    });
    await pool.query(`DROP SCHEMA IF EXISTS ${SCHEMA} CASCADE`);
    await pool.query(`CREATE SCHEMA ${SCHEMA}`);
    await pool.query(schemaSql());
    for (const statement of SEED) {
      await pool.query(statement);
    }
    repo = new KyselyWordRepository(createDb(pool));
  });

  afterAll(async () => {
    if (!pool) {
      return;
    }
    await pool.query(`DROP SCHEMA IF EXISTS ${SCHEMA} CASCADE`);
    await pool.end();
  });

  it('findWord：word_uid 与数字 id 都能查，未命中返回 null', async () => {
    const byUid = await repo.findWord('w_00000042');
    expect(byUid?.lemma).toBe('record');
    expect(byUid?.senses).toHaveLength(2);
    expect(byUid?.root_segments).toEqual(['re', 'cord']);
    expect(byUid?.tags).toEqual(['cet4', 'gk']);

    const byId = await repo.findWord('42');
    expect(byId?.word_uid).toBe('w_00000042');

    expect(await repo.findWord('w_99999999')).toBeNull();
  });

  it('findWordByLemma：按 lemma 精确匹配（大小写由路由层归一，见契约测试）', async () => {
    expect((await repo.findWordByLemma('record'))?.word_uid).toBe('w_00000042');
    expect(await repo.findWordByLemma('Record')).toBeNull();
  });

  it('findExamples：按 sense_no 升序、无义项（null）排最后', async () => {
    const rows = await repo.findExamples('42');
    expect(rows.map((row) => row.id)).toEqual(['9001', '9002', '9100']);
    expect(rows[2]?.sense_no).toBeNull();
  });

  it('findRelations：正向全类型 + 反向 lookalike，排除 rejected', async () => {
    const forward = await repo.findRelations('42');
    const synonym = forward.find((row) => row.relation_type === 'synonym');
    const lookalike = forward.find((row) => row.relation_type === 'lookalike');
    const antonym = forward.find((row) => row.relation_type === 'antonym');
    expect(synonym?.lemma).toBe('chronicle');
    expect(synonym?.confidence).toBe('0.91');
    expect(lookalike?.lemma).toBe('recorder');
    expect(antonym?.lemma).toBe('see');
    expect(forward.some((row) => row.word_uid === 'w_00000999')).toBe(false);

    const backward = await repo.findRelations('401');
    expect(backward.map((row) => row.word_uid)).toEqual(['w_00000042']);
  });

  it('findRelations：同义/反义反向可见，lookalike 行为不变', async () => {
    const synonymBackward = await repo.findRelations('91');
    expect(synonymBackward).toEqual([
      expect.objectContaining({
        related_word_id: '42',
        word_uid: 'w_00000042',
        lemma: 'record',
        relation_type: 'synonym',
        confidence: '0.91',
      }),
    ]);

    const antonymBackward = await repo.findRelations('1234');
    expect(antonymBackward).toEqual([
      expect.objectContaining({
        related_word_id: '42',
        word_uid: 'w_00000042',
        lemma: 'record',
        relation_type: 'antonym',
      }),
    ]);

    const lookalikeBackward = await repo.findRelations('401');
    expect(lookalikeBackward).toEqual([
      expect.objectContaining({
        related_word_id: '42',
        word_uid: 'w_00000042',
        relation_type: 'lookalike',
      }),
    ]);

    const lookalikeForward = (await repo.findRelations('42')).filter(
      (row) => row.relation_type === 'lookalike',
    );
    expect(lookalikeForward).toEqual([
      expect.objectContaining({ related_word_id: '401', word_uid: 'w_00000401' }),
    ]);
  });

  it('findCandidates：form_index 命中 + forms 里取 type', async () => {
    const saw = await repo.findCandidates('saw', 50);
    expect(saw.map((row) => [row.word_uid, row.hit, row.form_type])).toEqual([
      ['w_00001234', 'form', 'past'],
      ['w_00005678', 'lemma', null],
    ]);

    const record = await repo.findCandidates('record', 50);
    expect(record).toEqual([
      expect.objectContaining({ word_uid: 'w_00000042', hit: 'lemma' }),
    ]);
  });

  it('search：级优先（exact > prefix > form）、同级别按 freq_rank', async () => {
    const saw = await repo.search('saw', 20, 0);
    expect(saw.total).toBe(2);
    expect(saw.rows.map((row) => row.lemma)).toEqual(['saw', 'see']);

    const rec = await repo.search('rec', 20, 0);
    expect(rec.total).toBe(2);
    expect(rec.rows.map((row) => row.lemma)).toEqual(['record', 'recorder']);
    expect(rec.rows.every((row) => row.lvl === 1)).toBe(true);
  });

  it('findWordsByRefs：批量按 word_uid，未知 id 不返回', async () => {
    const rows = await repo.findWordsByRefs(['w_00001234', 'w_00000042', 'w_99999999']);
    expect(rows.map((row) => row.word_uid).sort()).toEqual(['w_00000042', 'w_00001234']);
  });

  it('findWordBands：只返回活动词的 word_uid+freq_band；NULL 保留，未知或已删除不返回', async () => {
    const rows = await repo.findWordBands([
      'w_00000042',
      'w_00004096',
      'w_00004097',
      'w_99999999',
    ]);
    expect(rows).toHaveLength(2);
    const byUid = new Map(rows.map((row) => [row.word_uid, row]));
    expect(byUid.get('w_00000042')).toEqual({ word_uid: 'w_00000042', freq_band: 1 });
    expect(byUid.get('w_00004096')).toEqual({ word_uid: 'w_00004096', freq_band: null });
    for (const row of rows) {
      expect(Object.keys(row).sort()).toEqual(['freq_band', 'word_uid']);
    }
    expect(await repo.findWordBands([])).toEqual([]);
  });

  it('findMorpheme：按 root_id 取词根', async () => {
    const morpheme = await repo.findMorpheme('1');
    expect(morpheme).toEqual(
      expect.objectContaining({ morpheme_uid: 'm_000123', text: 'cord', meaning_zh: '心' }),
    );
  });
});
