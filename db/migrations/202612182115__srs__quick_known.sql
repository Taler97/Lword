-- 2026-12-18: 新词「秒了」永久退出（docs/historyDesign/25-秒了-设计稿.md D4/D5）。
-- 仅放宽 study_attempts 的动作词表；不改表/列，不重写任何数据。
-- 同 PR 更新 db/baseline/03-svc_srs.sql，并在 docs/core/05-progress.md §3 留有 owner 批准。

BEGIN;

ALTER TABLE public.study_attempts DROP CONSTRAINT study_attempts_stage_check;
ALTER TABLE public.study_attempts
    ADD CONSTRAINT study_attempts_stage_check CHECK (stage IN ('review', 'first_recall', 'learn', 'quick_known'));

ALTER TABLE public.study_attempts DROP CONSTRAINT study_attempts_stage_rating_check;
ALTER TABLE public.study_attempts
    ADD CONSTRAINT study_attempts_stage_rating_check CHECK (
        (stage = 'learn' AND rating IS NULL)
        OR (stage = 'review' AND rating IN ('again', 'hard', 'good', 'easy'))
        OR (stage = 'first_recall' AND rating IN ('again', 'hard', 'good'))
        OR (stage = 'quick_known' AND rating IS NULL)
    );

COMMIT;
