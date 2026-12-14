\set ON_ERROR_STOP on

-- ============================================================
-- WordNet 3.0 -> svc_word.word_examples / word_relations
-- 前置：CSV 已在 /tmp/wordnetload/（由 seeds/build_wordnet.py 生成）
-- 只写 svc_word，不碰 svc_srs / svc_user / svc_train / svc_read / svc_stats。
-- 幂等：examples 用 WHERE NOT EXISTS；relations 用 ON CONFLICT DO NOTHING。
-- ============================================================

\connect svc_word
SET ROLE svc_word;

BEGIN;

CREATE TEMP TABLE _examples (
    word_uid text,
    sentence_en text
) ON COMMIT DROP;

\copy _examples FROM '/tmp/wordnetload/wordnet_examples.csv' WITH (FORMAT csv, HEADER true)

INSERT INTO word_examples (
    word_id, sense_no, sentence_en, sentence_zh, source, audio_url, is_pair
)
SELECT
    w.id, NULL, e.sentence_en, NULL, 'wordnet', NULL, false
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

CREATE TEMP TABLE _relations (
    word_uid text,
    related_word_uid text,
    relation_type text,
    source text,
    confidence text,
    audit_status text
) ON COMMIT DROP;

\copy _relations FROM '/tmp/wordnetload/wordnet_relations.csv' WITH (FORMAT csv, HEADER true)

INSERT INTO word_relations (
    word_id, related_word_id, relation_type,
    weight, source, confidence, audit_status
)
SELECT
    LEAST(a.id, b.id),
    GREATEST(a.id, b.id),
    r.relation_type,
    0,
    r.source,
    r.confidence::numeric(3,2),
    r.audit_status
FROM _relations r
JOIN words a ON a.word_uid = r.word_uid
JOIN words b ON b.word_uid = r.related_word_uid
WHERE a.id <> b.id
ON CONFLICT DO NOTHING;

COMMIT;
