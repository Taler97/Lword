-- 2026-12-19: 统一学习流程 v3（docs/design/26-统一学习流程设计稿.md §2.8 / D12）。
-- 依据 owner 在 PR #91 合并后「开始实现吧已经合并了」的授权，docs/core/05-progress.md B-23 已登记。
-- 旧 5 态 -> 新 3 态；删除 kind 与 initial 计数；study_attempts 加 choice / elapsed_ms 与映射 CHECK。
-- migration 先保存回滚场景 A 所需的旧值快照（同库，不删旧业务行）；同 PR 更新 db/baseline/03-svc_srs.sql。

BEGIN;

-- 回滚场景 A 的切换前快照。成功上线后它们仍在同库，只有回滚模板在恢复后删除。
CREATE TABLE public.srs_unified_20261219_item_backup (
    id bigint NOT NULL,
    state character varying(24) NOT NULL,
    kind character varying(8) NOT NULL,
    CONSTRAINT srs_unified_20261219_item_backup_pkey PRIMARY KEY (id)
);
ALTER TABLE public.srs_unified_20261219_item_backup OWNER TO svc_srs;
INSERT INTO public.srs_unified_20261219_item_backup (id, state, kind)
SELECT id, state, kind FROM public.study_plan_items;

CREATE TABLE public.srs_unified_20261219_plan_backup (
    id bigint NOT NULL,
    initial_review_count integer NOT NULL,
    initial_new_count integer NOT NULL,
    CONSTRAINT srs_unified_20261219_plan_backup_pkey PRIMARY KEY (id)
);
ALTER TABLE public.srs_unified_20261219_plan_backup OWNER TO svc_srs;
INSERT INTO public.srs_unified_20261219_plan_backup (id, initial_review_count, initial_new_count)
SELECT id, initial_review_count, initial_new_count FROM public.study_plans;

-- 旧 5 态 -> 新 3 态。不认识的旧值是数据错误，迁移应失败而不是静默归类。
ALTER TABLE public.study_plan_items DROP CONSTRAINT study_plan_items_kind_state_check;
ALTER TABLE public.study_plan_items DROP CONSTRAINT study_plan_items_state_check;
ALTER TABLE public.study_plan_items DROP CONSTRAINT study_plan_items_kind_check;
UPDATE public.study_plan_items SET state = CASE
    WHEN state IN ('waiting_review', 'waiting_learn', 'waiting_recall') THEN 'waiting_answer'
    WHEN state IN ('done_remembered', 'done_not_remembered') THEN 'done'
    ELSE state
END;
ALTER TABLE public.study_plan_items ADD CONSTRAINT study_plan_items_state_check
    CHECK (state IN ('waiting_answer', 'showing_detail', 'done'));
ALTER TABLE public.study_plan_items DROP COLUMN kind;

ALTER TABLE public.study_plans DROP CONSTRAINT study_plans_initial_counts_check;
ALTER TABLE public.study_plans DROP COLUMN initial_review_count;
ALTER TABLE public.study_plans DROP COLUMN initial_new_count;

-- 三选一/用时只对新流程 attempt 有值；旧 attempts 全为 NULL，保持可读。
ALTER TABLE public.study_attempts ADD COLUMN choice character varying(8);
ALTER TABLE public.study_attempts ADD COLUMN elapsed_ms integer;
ALTER TABLE public.study_attempts ADD CONSTRAINT study_attempts_choice_check
    CHECK (choice IS NULL OR choice IN ('instant', 'unknown', 'known'));
ALTER TABLE public.study_attempts ADD CONSTRAINT study_attempts_choice_elapsed_check
    CHECK ((choice IS NULL AND elapsed_ms IS NULL) OR (choice IS NOT NULL AND elapsed_ms IS NOT NULL));
ALTER TABLE public.study_attempts ADD CONSTRAINT study_attempts_elapsed_ms_check
    CHECK (elapsed_ms IS NULL OR elapsed_ms BETWEEN 0 AND 10000);

-- first_recall 放宽 easy（新词答得快）；旧 learn / quick_known 仍只允许 rating NULL。
ALTER TABLE public.study_attempts DROP CONSTRAINT study_attempts_stage_rating_check;
ALTER TABLE public.study_attempts ADD CONSTRAINT study_attempts_stage_rating_check CHECK (
    (stage = 'learn' AND rating IS NULL)
    OR (stage = 'review' AND rating IN ('again', 'hard', 'good', 'easy'))
    OR (stage = 'first_recall' AND rating IN ('again', 'hard', 'good', 'easy'))
    OR (stage = 'quick_known' AND rating IS NULL)
);

-- choice / elapsed 的派生映射必须与 docs/design/26 D2/D3 一致。
-- instant 只在 quick_known 且 rating NULL；unknown=again；known 按用时 easy/good/hard/easy。
ALTER TABLE public.study_attempts ADD CONSTRAINT study_attempts_choice_rating_check CHECK (
    choice IS NULL
    OR (choice = 'instant' AND stage = 'quick_known' AND rating IS NULL)
    OR (choice = 'unknown' AND stage IN ('first_recall', 'review') AND rating = 'again')
    OR (choice = 'known'
        AND stage IN ('first_recall', 'review')
        AND (
            (elapsed_ms < 2000 AND rating = 'easy')
            OR (elapsed_ms >= 2000 AND elapsed_ms < 5000 AND rating = 'good')
            OR (elapsed_ms >= 5000 AND elapsed_ms < 10000 AND rating = 'hard')
            OR (elapsed_ms = 10000 AND rating = 'easy')
        ))
);

-- 只索引新流程的正常待结算 attempt；排除 instant 与旧 review again 的空 review_record_id。
CREATE INDEX idx_sa_pending ON public.study_attempts USING btree (plan_id, created_at, id)
    WHERE choice IN ('unknown', 'known') AND review_record_id IS NULL;

COMMIT;
