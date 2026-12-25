-- 2026-12-24: SRS 换书重开（PR #109 design srs-book-switch-reset-设计稿.md §2.6 / §2.10）。
-- 目标形态一次落地。不要在新旧二进制混跑时执行：本迁移删除了旧唯一约束
-- study_plans_user_local_date_key，旧二进制按 (user_id, local_date) 推断
-- ON CONFLICT 将失败。必须按维护窗口停写、确认旧进程退出后执行；或拆成
-- expand（只加列/CHECK）→ 部署 round-aware flag off → contract（本段约束/索引）。
-- 同一 PR 更新 db/baseline/03-svc_srs.sql；不重写、不删除旧学习和 FSRS 数据。

BEGIN;

ALTER TABLE public.study_plans
    ADD COLUMN round_no smallint NOT NULL DEFAULT 1,
    ADD COLUMN superseded_at timestamp with time zone;

ALTER TABLE public.study_plans DROP CONSTRAINT study_plans_user_local_date_key;
ALTER TABLE public.study_plans ADD CONSTRAINT study_plans_user_local_date_round_no_key
    UNIQUE (user_id, local_date, round_no);
CREATE UNIQUE INDEX study_plans_one_active_user_date_idx
    ON public.study_plans (user_id, local_date) WHERE superseded_at IS NULL;
ALTER TABLE public.study_plans ADD CONSTRAINT study_plans_round_no_check
    CHECK (round_no BETWEEN 1 AND 2);
ALTER TABLE public.study_plans ADD CONSTRAINT study_plans_round2_active_check
    CHECK (round_no = 1 OR superseded_at IS NULL);

COMMIT;
