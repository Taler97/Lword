-- 2026-12-19: v3 上线回补：生产从 v2 直接切到 v3，未单独应用 202612182115__srs__quick_known.sql，
-- 所以 study_attempts_stage_check 仍只有 review / first_recall / learn，first instant 抛 SQLSTATE 23514。
-- 本迁移只把 stage CHECK 补齐为已合并 v3 baseline 的四值；不改列、不改数据。
-- 切流当天已在生产库执行同一约束修复；此文件让仓库迁移链与生产一致。

BEGIN;

ALTER TABLE public.study_attempts DROP CONSTRAINT study_attempts_stage_check;
ALTER TABLE public.study_attempts
    ADD CONSTRAINT study_attempts_stage_check CHECK (stage IN ('review', 'first_recall', 'learn', 'quick_known'));

COMMIT;
