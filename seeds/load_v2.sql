\set ON_ERROR_STOP on

-- ============================================================
-- v2 数据装载：ECDICT -> svc_word / svc_srs / svc_user
-- 前置：CSV 已在 /tmp/v2load/（由 seeds/build_v2_from_ecdict.py 生成）
-- 不写入 user_words / review_records / daily_draws / morphemes /
-- word_examples / word_relations。
-- ============================================================

-- ---------- svc_word ----------
\connect svc_word
SET ROLE svc_word;
BEGIN;
CREATE TEMP TABLE _words (
    word_uid text,
    lemma text,
    entry_type text,
    phonetic_uk text,
    audio_url text,
    freq_rank integer,
    freq_band smallint,
    tags text,
    senses text,
    forms text,
    form_index text,
    root_status text,
    source text,
    source_key text,
    source_hash text
) ON COMMIT DROP;

\copy _words FROM '/tmp/v2load/words.csv' WITH (FORMAT csv, HEADER true)

INSERT INTO words (
    word_uid, lemma, entry_type, phonetic_uk, audio_url,
    freq_rank, freq_band, tags, senses, forms, form_index,
    root_status, source, source_key, source_hash
)
SELECT
    word_uid, lemma, entry_type, phonetic_uk, audio_url,
    freq_rank, freq_band, tags::text[], senses::jsonb, forms::jsonb, form_index::text[],
    root_status, source, source_key, source_hash
FROM _words
ON CONFLICT (lemma) DO UPDATE SET
    entry_type = EXCLUDED.entry_type,
    phonetic_uk = EXCLUDED.phonetic_uk,
    audio_url = EXCLUDED.audio_url,
    freq_rank = EXCLUDED.freq_rank,
    freq_band = EXCLUDED.freq_band,
    tags = EXCLUDED.tags,
    senses = EXCLUDED.senses,
    forms = EXCLUDED.forms,
    form_index = EXCLUDED.form_index,
    root_status = CASE
        WHEN words.root_status = 'done' THEN 'done'
        ELSE EXCLUDED.root_status
    END,
    source = EXCLUDED.source,
    source_key = EXCLUDED.source_key,
    source_hash = EXCLUDED.source_hash,
    updated_at = now();
COMMIT;

-- ---------- svc_srs ----------
\connect svc_srs
SET ROLE svc_srs;
BEGIN;
CREATE TEMP TABLE _books (
    book_uid text,
    name text,
    category text,
    difficulty text,
    kind text,
    rule text,
    word_uids text,
    total_count integer
) ON COMMIT DROP;

\copy _books FROM '/tmp/v2load/books.csv' WITH (FORMAT csv, HEADER true)

INSERT INTO books (book_uid, name, category, difficulty, kind, rule, word_uids, total_count)
SELECT
    book_uid, name, category,
    NULLIF(difficulty, '')::smallint,
    kind,
    NULLIF(rule, '')::jsonb,
    word_uids::text[],
    total_count
FROM _books
ON CONFLICT (book_uid) DO UPDATE SET
    name = EXCLUDED.name,
    category = EXCLUDED.category,
    difficulty = EXCLUDED.difficulty,
    kind = EXCLUDED.kind,
    rule = EXCLUDED.rule,
    word_uids = EXCLUDED.word_uids,
    total_count = EXCLUDED.total_count,
    updated_at = now();
COMMIT;

-- ---------- svc_user ----------
\connect svc_user
SET ROLE svc_user;
BEGIN;
CREATE TEMP TABLE _users (
    id bigint,
    user_uid text,
    email text,
    password_hash text,
    nickname text
) ON COMMIT DROP;

\copy _users FROM '/tmp/v2load/users.csv' WITH (FORMAT csv, HEADER true)

INSERT INTO users (id, user_uid, email, password_hash, nickname)
SELECT id, user_uid, email, password_hash, nickname FROM _users
ON CONFLICT (id) DO UPDATE SET
    user_uid = EXCLUDED.user_uid,
    email = EXCLUDED.email,
    password_hash = EXCLUDED.password_hash,
    nickname = EXCLUDED.nickname,
    updated_at = now();

SELECT setval(
    pg_get_serial_sequence('users', 'id'),
    GREATEST((SELECT max(id) FROM users), 1),
    true
);

CREATE TEMP TABLE _settings (
    user_id bigint,
    daily_new_words integer,
    current_book_uid text,
    auto_popup_discern text,
    hint_enabled text,
    fsrs_model_kind text
) ON COMMIT DROP;

\copy _settings FROM '/tmp/v2load/user_settings.csv' WITH (FORMAT csv, HEADER true)

INSERT INTO user_settings (
    user_id, daily_new_words, current_book_uid,
    auto_popup_discern, hint_enabled, fsrs_model_kind
)
SELECT
    user_id, daily_new_words, current_book_uid,
    auto_popup_discern::boolean, hint_enabled::boolean, fsrs_model_kind
FROM _settings
ON CONFLICT (user_id) DO UPDATE SET
    daily_new_words = EXCLUDED.daily_new_words,
    current_book_uid = EXCLUDED.current_book_uid,
    auto_popup_discern = EXCLUDED.auto_popup_discern,
    hint_enabled = EXCLUDED.hint_enabled,
    fsrs_model_kind = EXCLUDED.fsrs_model_kind,
    updated_at = now();
COMMIT;
