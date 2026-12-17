-- 2026-12-17: srs v2 语义上线。设置项从“每日新词量”改为“每日记住量”，
-- 只改名称与约束/注释，不改 5–50 范围和既有值。依据 PR #74 设计稿 §1。

BEGIN;
ALTER TABLE public.user_settings RENAME COLUMN daily_new_words TO daily_remember_limit;
ALTER TABLE public.user_settings RENAME CONSTRAINT user_settings_daily_new_words_check TO user_settings_daily_remember_limit_check;
COMMENT ON COLUMN public.user_settings.daily_remember_limit IS '每日记住量上限，范围 5-50；由 srs v2 学习计划使用';
COMMIT;
