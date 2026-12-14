-- ============================================================
-- svc_user v2 联动（只加列，不删旧列）
-- 用法：psql -d svc_user -v ON_ERROR_STOP=1 -f db/rebuild/user_v2.sql
-- 先加 current_book_uid；服务双读切换后再删 current_book_id。
-- ============================================================

\set ON_ERROR_STOP on
SET ROLE svc_user;

BEGIN;

ALTER TABLE user_settings
    ADD COLUMN IF NOT EXISTS current_book_uid varchar(32);

COMMENT ON COLUMN user_settings.current_book_uid IS
    'v2 词书对外 ID；对应 svc_srs.books.book_uid；切换稳定后再删 current_book_id';

COMMIT;
