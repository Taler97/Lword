-- 2026-12-15: articles 增加署名/出处/许可三列，供公版/CC 阅读素材合规记录。
-- 依据：docs/core/05-progress.md B-13（已同意）。

BEGIN;

ALTER TABLE public.articles
    ADD COLUMN IF NOT EXISTS author character varying(255),
    ADD COLUMN IF NOT EXISTS source_url text,
    ADD COLUMN IF NOT EXISTS license character varying(64);

COMMIT;
