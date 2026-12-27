-- 2026-12-24: auth-service 邮箱验证码注册（Resend）。
-- 依据：services/auth-service/design/邮箱验证码注册设计.md（PR #114 已合并）；docs/core/05-progress.md B-25 / §1.35。
-- owner 已明确同意数据层；新增 auth_email_codes 一张表，不修改 accounts 列、不回填旧账号。
-- 同 PR 更新 db/baseline/07-svc_auth.sql。

BEGIN;

CREATE TABLE public.auth_email_codes (
    email character varying(128) NOT NULL,
    code_hash character(64),
    expires_at timestamp without time zone,
    failed_attempts integer DEFAULT 0 NOT NULL,
    sent_at timestamp without time zone,
    window_started_at timestamp without time zone,
    send_count integer DEFAULT 0 NOT NULL,
    invalidated_at timestamp without time zone,
    updated_at timestamp without time zone DEFAULT now() NOT NULL,
    CONSTRAINT auth_email_codes_failed_attempts_check CHECK ((failed_attempts >= 0)),
    CONSTRAINT auth_email_codes_send_count_check CHECK ((send_count >= 0))
);

ALTER TABLE public.auth_email_codes OWNER TO svc_auth;

ALTER TABLE ONLY public.auth_email_codes
    ADD CONSTRAINT auth_email_codes_pkey PRIMARY KEY (email);

CREATE TRIGGER trg_auth_email_codes_updated BEFORE UPDATE ON public.auth_email_codes FOR EACH ROW EXECUTE FUNCTION public.set_updated_at();

COMMIT;
