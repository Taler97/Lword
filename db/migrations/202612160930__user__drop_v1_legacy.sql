-- 2026-12-16: svc_user 直接切换 v2，清除已确认可丢弃的占位数据与全部 v1 结构。
-- 依据：services/user-service/design/user-service-v2重写设计稿.md §3.6、§5；owner 2026-12-16 明确同意。
-- 执行前置：svc_auth.accounts=0；只有占位数据 users id=1/u_local 与 user_settings user_id=1；无真实用户。
-- 执行顺序：先停止库写服务并快照；随后跑本迁移；新环境先跑更新后的 baseline，再跑本脚本（幂等）。

BEGIN;

DO $cleanup$
BEGIN
    -- 只允许已知的可丢弃占位数据；发现任何其他数据立即中止，避免误删。
    IF to_regclass('public.users') IS NOT NULL THEN
        IF EXISTS (
            SELECT 1 FROM public.users
            WHERE NOT (id = 1 AND user_uid = 'u_local' AND email = 'local@retain.invalid'
                       AND password_hash = '!' AND COALESCE(nickname, '') = 'local')
        ) THEN
            RAISE EXCEPTION 'svc_user v1 cleanup aborted: unexpected rows in users';
        END IF;
    END IF;

    IF EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = 'public' AND table_name = 'user_settings'
          AND column_name = 'current_book_id'
    ) THEN
        IF EXISTS (
            SELECT 1 FROM public.user_settings
            WHERE NOT (user_id = 1 AND daily_new_words = 20 AND current_book_id IS NULL
                       AND auto_popup_discern AND hint_enabled AND fsrs_model_kind = 'universal'
                       AND current_book_uid = 'b_cet4')
        ) THEN
            RAISE EXCEPTION 'svc_user v1 cleanup aborted: unexpected rows in user_settings';
        END IF;
    ELSIF EXISTS (SELECT 1 FROM public.user_settings) THEN
        -- 本地/新环境 baseline 后重跑时不应有用户数据；不猜测，必须人工确认。
        RAISE EXCEPTION 'svc_user v1 cleanup aborted: user_settings is not empty';
    END IF;
END
$cleanup$;

ALTER TABLE public.user_settings DROP CONSTRAINT IF EXISTS user_settings_user_id_fkey;
DELETE FROM public.user_settings WHERE user_id = 1;
ALTER SEQUENCE public.user_settings_id_seq RESTART WITH 1;
ALTER TABLE public.user_settings DROP COLUMN IF EXISTS current_book_id;
DROP TABLE IF EXISTS public.users;

COMMENT ON COLUMN public.user_settings.current_book_uid IS
    '当前词书对外 ID；对应 svc_srs.books.book_uid；NULL 表示尚未选择词书';

COMMIT;
