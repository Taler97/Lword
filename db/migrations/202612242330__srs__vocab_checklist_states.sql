-- 2026-12-24: 新用户词汇清单（docs/design/30-新用户词汇清单测试设计稿.md §3）。
-- owner 2026-12-24 明确授权实现数据层；docs/core/05-progress.md §3 已登记。
-- 新增单用户单行的清单终态快照表；不改旧表、不回填、不迁移旧数据。
-- 同 PR 更新 db/baseline/03-svc_srs.sql；临时库回放后再合并。

BEGIN;

CREATE TABLE public.vocab_checklist_states (
    user_id bigint NOT NULL,
    checklist_version character varying(32) NOT NULL,
    state character varying(12) NOT NULL,
    book_uid character varying(32) NOT NULL,
    checked_word_ids text[] NOT NULL DEFAULT '{}'::text[],
    completed_at timestamp with time zone,
    skipped_at timestamp with time zone,
    updated_at timestamp with time zone NOT NULL DEFAULT now(),
    CONSTRAINT vocab_checklist_states_pkey PRIMARY KEY (user_id),
    CONSTRAINT vocab_checklist_states_state_check CHECK (((state)::text = ANY ((ARRAY['completed'::character varying, 'skipped'::character varying])::text[]))),
    CONSTRAINT vocab_checklist_states_state_timestamps_check CHECK (
        ((state)::text = 'completed'::text AND completed_at IS NOT NULL AND skipped_at IS NULL)
        OR ((state)::text = 'skipped'::text AND completed_at IS NULL AND skipped_at IS NOT NULL AND cardinality(checked_word_ids) = 0)
    )
);
ALTER TABLE public.vocab_checklist_states OWNER TO svc_srs;

COMMIT;
