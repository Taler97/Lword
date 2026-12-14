\set ON_ERROR_STOP on

-- ============================================================
-- BAWF -> svc_word.morphemes + words.root_*
-- 前置：CSV 已在 /tmp/rootsload/（由 seeds/build_roots.py 生成）
-- 只更新 entry_type='word' 且 root_status='pending' 的词；
-- 非标词保持 root_status='done'，没有 BAWF 行的词保持 pending。
-- 幂等：morphemes ON CONFLICT DO NOTHING；words 只改 pending。
-- ============================================================

\connect svc_word
SET ROLE svc_word;

BEGIN;

CREATE TEMP TABLE _morphemes (
    morpheme_uid text,
    text text,
    kind text,
    homograph_no smallint,
    meaning_zh text,
    meaning_en text,
    origin text,
    etymology text,
    allomorphs text,
    free_word_uid text,
    source text
) ON COMMIT DROP;

\copy _morphemes FROM '/tmp/rootsload/morphemes.csv' WITH (FORMAT csv, HEADER true)

INSERT INTO morphemes (
    morpheme_uid, text, kind, homograph_no, meaning_zh, meaning_en,
    origin, etymology, allomorphs, free_word_uid, source
)
SELECT
    morpheme_uid, text, kind, homograph_no,
    NULLIF(meaning_zh, ''),
    NULLIF(meaning_en, ''),
    NULLIF(origin, ''),
    NULLIF(etymology, ''),
    allomorphs::jsonb,
    NULLIF(free_word_uid, ''),
    source
FROM _morphemes
ON CONFLICT (text, kind, homograph_no) DO NOTHING;

CREATE TEMP TABLE _roots (
    word_uid text,
    status text,
    root_text text,
    root_segments text,
    root_confidence text
) ON COMMIT DROP;

\copy _roots FROM '/tmp/rootsload/word_roots.csv' WITH (FORMAT csv, HEADER true)

UPDATE words w
SET
    root_id = m.id,
    root_status = 'done',
    root_segments = NULLIF(r.root_segments, '')::jsonb,
    root_confidence = NULLIF(r.root_confidence, '')::numeric(3,2)
FROM _roots r
JOIN LATERAL (
    SELECT id
    FROM morphemes
    WHERE kind = 'root' AND text = r.root_text
    ORDER BY id
    LIMIT 1
) m ON true
WHERE w.word_uid = r.word_uid
  AND r.status = 'done'
  AND w.entry_type = 'word'
  AND w.root_status = 'pending';

UPDATE words w
SET
    root_status = 'failed',
    root_id = NULL,
    root_segments = NULL,
    root_confidence = NULL
FROM _roots r
WHERE w.word_uid = r.word_uid
  AND r.status = 'failed'
  AND w.entry_type = 'word'
  AND w.root_status = 'pending';

COMMIT;
