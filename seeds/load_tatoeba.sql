\set ON_ERROR_STOP on

-- ============================================================
-- Tatoeba -> svc_word.word_examples
-- 前置：CSV 已在 /tmp/tatoebaload/（由 seeds/build_tatoeba.py 生成）
-- 只补“没有 WordNet 例句”的词；不写词形、关系、其他库。
-- 幂等：同一 (word_id, sentence_en) 不重复。
-- ============================================================

\connect svc_word
SET ROLE svc_word;

BEGIN;

CREATE TEMP TABLE _examples (
    word_uid text,
    sentence_en text,
    sentence_zh text,
    is_pair text
) ON COMMIT DROP;

\copy _examples FROM '/tmp/tatoebaload/tatoeba_examples.csv' WITH (FORMAT csv, HEADER true)

INSERT INTO word_examples (
    word_id, sense_no, sentence_en, sentence_zh, source, audio_url, is_pair
)
SELECT
    w.id,
    NULL,
    e.sentence_en,
    NULLIF(e.sentence_zh, ''),
    'tatoeba',
    NULL,
    e.is_pair::boolean
FROM _examples e
JOIN words w ON w.word_uid = e.word_uid
WHERE e.sentence_en IS NOT NULL
  AND e.sentence_en <> ''
  AND NOT EXISTS (
      SELECT 1
      FROM word_examples x
      WHERE x.word_id = w.id
        AND x.sentence_en = e.sentence_en
        AND x.deleted_at IS NULL
  );

COMMIT;
