# 03 · 数据表设计

> 7 个服务 = 7 个独立库。无跨库外键、无跨库 JOIN。服务间数据关联靠 `user_id` / `word_id` 等业务 ID，通过接口传递。
>
> 身份域以本文 §1 为准（`svc_auth` + `svc_user`）；词/学习/阅读/统计域以本文对应各节、[db/baseline/](../../db/baseline/) 与 [db/migrations/](../../db/migrations/) 为准。[14-数据库设计v2.md](../historyDesign/14-数据库设计v2.md)、[15-v2-跨库改造.md](../historyDesign/15-v2-跨库改造.md) 已标为历史设计稿，仅供追溯；冲突时以本文和实际 baseline/migration 为准。

## 0. 全局约定

- 以下为通用设计约定，**不是对现有每张表的逐列断言**；具体列、主键与索引以各节 DDL 和 [db/baseline/](../../db/baseline/) 为准。
- 内部主键以各节为准（多为 `bigint` identity）；对外只暴露带前缀的字符串 ID（如 `w_00000042`、`b_…`、`u_…`），防枚举。
- 并非所有表都有 `created_at`/`updated_at`（例如 `svc_srs.notebook_entries` 用 `added_at`/`removed_at`）；新表在各自小节列明。
- 软删除只在显式声明处使用（通常是可空 `removed_at`/`deleted_at`）；不要假定所有表都有软删列。
- 时间列按各处声明存 UTC；`timestamp without time zone` 要靠应用写 UTC（如 `now() AT TIME ZONE 'UTC'`），不要依赖数据库 session 时区。

---

## 1. 身份域：svc_auth（账号与鉴权库） / svc_user（用户设置库）

> 当前结构（2026-12-16 清理后）：账号归 `svc_auth.accounts`，`svc_user` 只剩 `user_settings` 一张表，不再保留旧 `users` 表。owner 确认当前没有真实用户后已直接切换到 v2：`db/migrations/202612160930__user__drop_v1_legacy.sql` 删除占位 `u_local` 的设置行以及旧 `users`、`current_book_id` 和旧外键；`db/baseline/01-svc_user.sql` 是清理后的空表基线。`svc_auth` 结构以 `db/baseline/07-svc_auth.sql` 与 migration 为准。
>
> 2026-12-24 按已批准 RFC 新增 `svc_auth.auth_email_codes`（见 §1.2），用于注册邮箱验证码与发送限流；没有回填旧账号。

### 1.1 svc_auth.accounts
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK identity | 全局 `user_id`，永不复用；对外只暴露 `user_uid` |
| user_uid | varchar(32) UNIQUE | 对外 ID，如 `u_000001` |
| email | varchar(128) UNIQUE | 小写归一后存储 |
| password_hash | varchar(255) | `scrypt$n$r$p$salt_b64$digest_b64`（与现有格式兼容） |
| nickname | varchar(64) | 可空 |
| status | varchar(16) | `active` / `disabled` |
| email_verified_at | timestamp | 可空；2026-12-24 起新注册验证码校验成功时写 `now()`，存量账号保持 `NULL`（不回填） |
| password_changed_at | timestamp | 改密时间 |
| failed_attempts | int | 连续登录失败次数 |
| locked_until | timestamp | 可空，登录暂时锁定截止时间 |
| created_at / updated_at | timestamp | UTC |

索引：`uk_accounts_email`、`uk_accounts_user_uid`。

### 1.2 svc_auth.auth_email_codes（邮箱验证码注册，2026-12-24）

每个归一化邮箱一行，保存最近一次验证码的哈希与发送限流状态；消费或作废后保留该行，以维持小时窗口计数。见 [邮箱验证码注册设计](../../services/auth-service/design/邮箱验证码注册设计.md) 与 [migration](../../db/migrations/202612241630__auth__email_codes.sql)。

| 列 | 类型 | 说明 |
|---|---|---|
| email | varchar(128) PK | 归一化小写邮箱；一个邮箱一行 |
| code_hash | char(64) | 可空；`HMAC-SHA-256(pepper, normalized_email + 0x00 + code)` 的小写 hex，不存明文码 |
| expires_at | timestamp | 可空；当前验证码过期时间 |
| failed_attempts | int NOT NULL DEFAULT 0 | `CHECK (failed_attempts >= 0)`；达到应用配置上限即作废当前码 |
| sent_at | timestamp | 可空；最近一次成功发信时间，用于重发冷却 |
| window_started_at | timestamp | 可空；每邮箱小时窗口起点 |
| send_count | int NOT NULL DEFAULT 0 | `CHECK (send_count >= 0)`；本窗口发送尝试数（含提供方失败） |
| invalidated_at | timestamp | 可空；新码写入时清空，成功消费、错误耗尽或发信失败时置 `now()` |
| updated_at | timestamp NOT NULL DEFAULT now() | 由 `set_updated_at()` 触发器维护 |

无额外索引（`email` 主键）；挑战读取与消费在事务内 `SELECT ... FOR UPDATE`，新注册的账号/首条会话写入与验证码消费同事务。

### 1.3 svc_auth.auth_sessions（refresh 会话链）
| 列 | 类型 | 说明 |
|---|---|---|
| session_id | varchar(32) PK | 本条 refresh 记录 ID |
| user_id | bigint | 指向 `accounts.id` |
| family_id | varchar(32) | 一次登录产生的轮换链 |
| refresh_token_hash | char(64) UNIQUE | refresh token 的 SHA-256，不存原文 |
| created_at | timestamp | 签发时间 |
| expires_at | timestamp | refresh 过期时间（默认 30 天） |
| last_used_at | timestamp | 最近使用/轮换时间 |
| revoked_at | timestamp | 可空；非空即失效 |

### 1.4 svc_auth.service_clients（服务间凭证）
| 列 | 类型 | 说明 |
|---|---|---|
| client_id | varchar(32) PK | 如 `srs` / `read` / `stats` / `train` / `trainer` |
| secret_hash | char(64) | client secret 的 SHA-256 |
| scopes | jsonb | 允许申请的 scope 数组 |
| enabled | boolean | 可单独停用 |
| created_at / updated_at / last_used_at | timestamp | |

### 1.5 svc_auth.auth_events（P1 可选）
`id`、`user_id`、`event`、`outcome`、`ip_hash`、`user_agent_hash`、`detail`、`created_at`；只记事件，不记口令/token 原文/完整邮箱。

### 1.6 svc_user.user_settings（一对一）
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| user_id | bigint UNIQUE | 对应 `svc_auth.accounts.id`（跨库引用，不建外键） |
| daily_remember_limit | int NOT NULL | 每日任务上限 N（统一流程下是每日计划的 `planned_n`，不是「记住数」），默认 20，范围 5–50；只在 `study/enter` 生成新计划时读取，旧计划不受后续改设置影响 |
| current_book_uid | varchar(32)，可空 | 当前词书（对应 `svc_srs.books.book_uid`）；`NULL` 表示未选择；旧 `current_book_id` 已于 2026-12-16 删除 |
| auto_popup_discern | bool | 默认 true |
| hint_enabled | bool | 默认 true |
| fsrs_model_kind | varchar(16) | universal / personalized |
| created_at / updated_at | timestamp | |

> 清理后 `user_settings` 为空，`user_id` 不再有指向旧 `users` 的外键。设置行在用户首次读写设置时按已验签 access token 的数值 `sub` 懒建；`svc_user.users` 已删除，不再有账号数据迁移或稳定等待期。

---

## 2. svc_word（单词服务库）

### 2.1 words
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| word_uid | varchar(32) UNIQUE | 对外 ID `w_xxxxxxxx` |
| lemma | varchar(128) | 词元（归一后的标准拼写） |
| phonetic_uk / phonetic_us | varchar(64) | |
| audio_url | varchar(255) | |
| pos | varchar(32) | 词性 |
| gloss_zh | text | 中文释义 |
| gloss_en | text | 英文释义 |
| freq_band | tinyint | 1 高频 / 2 中频 / 3 低频 |
| created_at / updated_at | timestamp | |

索引：`uk_lemma`（词元唯一）、`idx_freq_band`。

### 2.2 word_inflections（词形变化，支持词元归一）
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| word_id | bigint | 指向 words.id |
| form | varchar(128) | 变形拼写，如 running |
| form_type | varchar(32) | plural/past/past_participle/present_participle/comparative… |
| is_lemma | bool | 是否词元本身 |

索引：`idx_form`（**核心**：`running` → 反查 lemma，O(1)）、`idx_word_id`。

### 2.3 word_relations
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| word_id | bigint | 主词 |
| related_word_id | bigint | 关联词 |
| relation_type | varchar(16) | synonym/antonym/lookalike/derivative |
| diff_tag | varchar(32) | 差异标签（八类之一） |
| diff_note | varchar(200) | 差异说明 ≤40 字，存 200 防溢出 |
| example_pair_id | bigint | 对比例句（可空） |
| weight | int | 展示排序权重 |
| audit_status | varchar(16) | pending/approved/rejected |
| created_at / updated_at | timestamp | |

索引：`idx_word_type` (word_id, relation_type)、`uk_word_related_type` (word_id, related_word_id, relation_type)。

### 2.4 word_examples
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| word_id | bigint | |
| sentence_en | text | |
| sentence_zh | text | |
| source | varchar(64) | 来源 |
| audio_url | varchar(255) | |
| is_pair | bool | 是否对比例句 |
| created_at | timestamp | |

索引：`idx_word_id`。

---

## 3. svc_srs（学习复习服务库）—— 心脏

### 3.1 books
`books` 为词书元信息：`id`、`book_uid`（对外 `b_...`，唯一）、`name`、`category`、`difficulty`、`kind`（static/dynamic）、`rule jsonb`、`word_uids text[]`、`total_count`、`created_at/updated_at`；索引 `idx_books_words` (word_uids gin)。当前词书由 `svc_user.user_settings.current_book_uid` 指向本表 `book_uid`。

### 3.2 daily_draws（v1 每日抽词快照）
v1 旧流程表：`id`、`user_id`、`draw_date`、`book_uid`、`word_uids text[]`、`cursor`、`created_at/updated_at`，唯一 `(user_id, draw_date, book_uid)`。v2 队列改由 `study_plans/study_plan_items` 持有，本表只保留历史数据，新流程不读写。

### 3.3 user_words（用户 × 单词，每词一行）—— 调度核心
| 列 | 类型 | 说明 |
|---|---|---|
| id / user_id / word_uid | bigint / bigint / varchar(32) | 唯一 `(user_id, word_uid)`；无跨库 FK |
| fsrs_state | varchar(12)，可空 | learning / review / relearning；空表示尚未首评 |
| stability / difficulty | double，可空 | FSRS 状态 |
| next_review_at / last_review_at | timestamp，可空 | **下次复习时间，队列表扫描此字段** |
| review_count / lapse_count | int NOT NULL | 成功评分次数 / 忘记次数 |
| last_rating | varchar(8) | again/hard/good/easy |
| consecutive_correct_no_hint / total_hints | int NOT NULL | 连续无提示答对 / 累计提示 |
| mastery | varchar(16) | 展示用 |
| initial_self_eval | varchar(8)，可空 | v1 遗留，CHECK 仍限 unknown/vague/known；v2 起停写，统一流程 instant 会置 NULL |
| book_uid / skipped_at | varchar(32) / timestamp，可空 | 来源词书 / 跳过（秒了或词汇清单勾选）时间；非 NULL 的词在跳过期间不进候选、不再学习复习；统一流程 instant 与清单 complete 共用跳过写形态（旧 FSRS/计数清空或清零）。用户可在秒杀名单逐词恢复：只删除当前用户该 skipped 行，词回到未学候选（不恢复旧 FSRS/计数） |
| created_at / updated_at | timestamp | |

CHECK：跳过时 `fsrs_state` 与 `next_review_at` 必为空；有 `fsrs_state` 时 `next_review_at` 必非空；非跳过行必须有 `fsrs_state`。索引：`idx_uw_due (user_id, next_review_at) WHERE fsrs_state IS NOT NULL`（到期扫描）、`idx_uw_skip`、`idx_uw_state`。

### 3.4 review_records（每次成功的 FSRS 评分推导一条）
| 列 | 类型 | 说明 |
|---|---|---|
| id / user_id / word_uid | bigint / bigint / varchar(32) | 无跨库 FK |
| rating | varchar(8) | again/hard/good/easy |
| hint_level | varchar(8) | none/l1/l2/l3 |
| state_before | varchar(12)，可空 | 首评前为 NULL |
| stability_before / difficulty_before | double，可空 | 首评前为 NULL |
| interval_before / elapsed_days | int，可空 | |
| state_after | varchar(12) | learning/review/relearning |
| stability_after / difficulty_after | double | |
| scheduled_days | int | 本次计算出的计划间隔 |
| model_kind | varchar(16) | universal/personalized |
| fsrs_version | smallint，可空 | |
| reviewed_at / created_at | timestamp | |

统一流程成功结算一条正常 pending 时写一条：`first_recall` 四档（含 easy）与 `review` 四档（含 again）都写本表；`learn` 与 `quick_known`（秒了）无评分、永不写本表。pending（含 `again`）在 compute-batch 成功前没有 record，`reviewed_at` 取 attempt 的 `created_at`，新写 `hint_level` 恒 `none`；旧版本写入的 `learn`/旧词 `review again` 留作历史。索引：`idx_rr_user_word (user_id, word_uid, reviewed_at)`、`idx_rr_user_time (user_id, reviewed_at)`。

### 3.5 study_plans / study_plan_items / study_attempts（v2 学习流程）
- `study_plans`：`id`、`plan_uid uuid` 唯一、`user_id`、`local_date`、`timezone text`、`book_uid`、`planned_n CHECK 5–50`、`round_no smallint NOT NULL DEFAULT 1 CHECK 1–2`、`superseded_at timestamptz NULL`、`created_at/updated_at`（UTC 语义）；唯一 `(user_id, local_date, round_no)`，部分唯一索引 `study_plans_one_active_user_date_idx (user_id, local_date) WHERE superseded_at IS NULL` 保证每个用户每个当地日只有一个当前计划；CHECK `round_no = 1 OR superseded_at IS NULL` 禁止归档第 2 轮。`round_no=1` 由 `study/enter` 正常建立，换书重开只能由 `/switch` 建一个 `round_no=2` 并在同一事务设置旧轮 `superseded_at`；同一 `local_date` 最多两轮，旧轮及其 items/attempts/FSRS 记录不删。当前计划=当天 `superseded_at IS NULL` 的行；到期结算按用户跨全部轮次查 pending。`planned_n` 是该轮建立时的 N 快照（第 2 轮用当前设置 clamp 值），候选不足时 `total_items` 可小于 N。**统一流程起已删除 `initial_review_count`/`initial_new_count` 两列及其 CHECK**；计划是否完成由全部 items 的 `state=done` 推导，无 `closed` 列。
- `study_plan_items`：`id`、`plan_id FK study_plans`、`word_uid`、`state`（仅 `waiting_answer` / `showing_detail` / `done`）、`queue_rank &gt;0`、`created_at/updated_at`；唯一 `(plan_id, word_uid)`、`(plan_id, queue_rank)`；`study_plan_items_state_check` 只许三值，**`kind` 列已删，两个 kind 约束不复存在**。索引 `idx_spi_plan_queue (plan_id, queue_rank)`、`idx_spi_plan_state (plan_id, state)`。队首是未完成项里 `queue_rank` 最小者；`answer` 置 `showing_detail`（仍同队首），`next` 置 `done` 并推进，`queue_rank` 固定不回队尾。旧五态经 migration 映射：waiting_review/waiting_learn/waiting_recall→waiting_answer，done_remembered/done_not_remembered→done；旧行不删，没有旧 `showing_detail`。
- `study_attempts`：`id`、`user_id`、`plan_id FK`、`word_uid`、`stage`（review/first_recall/learn/quick_known）、`rating` 可空、`choice varchar(8) 可空`（instant/unknown/known）、`elapsed_ms integer 可空`（0..10000）、`operation_id uuid`、`created_at`、`review_record_id bigint FK review_records` 可空；唯一 `(user_id, operation_id)`；索引 `idx_sa_user_time (user_id, created_at, id)`、`idx_sa_plan (plan_id, id)`、`idx_sa_pending (plan_id, created_at, id) WHERE choice IN ('unknown','known') AND review_record_id IS NULL`。每个已接受 answer 一条：instant → stage quick_known/rating NULL/choice instant/review_record_id NULL；普通 → stage review 或 first_recall 的 `choice/elapsed` 派生 rating（unknown=again；known &lt;2000 easy、2000–4999 good、5000–9999 hard、10000 easy），先 pending（review_record_id NULL），批成功后才回填。旧 attempts 的 `choice/elapsed_ms` 都为 NULL（不回溯）。
- `study_attempts_stage_check` 含四个 stage；`study_attempts_stage_rating_check` 现为 learn/quick_known 只准 NULL、review 四档、**first_recall 四档含 easy**。`study_attempts_choice_check`：NULL 或 instant/unknown/known；`study_attempts_choice_elapsed_check`：choice 与 elapsed_ms 同 NULL 或同非 NULL；`study_attempts_elapsed_ms_check`：NULL 或 0..10000；`study_attempts_choice_rating_check` 强制 instant→quick_known+rating NULL、unknown→again、known 的时间阈值映射（见 [docs/design/26 D2/D3](../design/26-统一学习流程设计稿.md)）。`idx_sa_pending` 只索引统一流程正常待结 attempt，排除 instant 与旧 review again 空 record 行。旧 `skipped_at`/quick_known 历史保留；`user_words.skipped_at` 非 NULL 的词不进入候选，只有用户调用 `POST /srs/quick-known/{word_id}/restore` 删除该 skipped 行后才回到未学候选（历史 attempts 保留，不复活旧 FSRS）。
migration 链：[202612172230__srs__study_plans.sql](../../db/migrations/202612172230__srs__study_plans.sql)（v2 三表）→ [202612182115__srs__quick_known.sql](../../db/migrations/202612182115__srs__quick_known.sql)（quick_known stage）→ **[202612190800__srs__unified_study_flow.sql](../../db/migrations/202612190800__srs__unified_study_flow.sql)**（统一流程 v3，2026-12-19 已上线，PR #92 / 47b0233，见 [05 §1.24](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#124-统一学习流程-v3-上线与验收2026-12-19已部署)）→ [202612191330__srs__quick_known_stage_check.sql](../../db/migrations/202612191330__srs__quick_known_stage_check.sql)（2026-12-19 上线后回补：v2→v3 直切漏了 #89 的 stage_check，生产 13:21 热修四值 CHECK，此文件待 PR 合并，无数据列改动）→ [202612242220__srs__book_switch_rounds.sql](../../db/migrations/202612242220__srs__book_switch_rounds.sql)（2026-12-24，换书重开：给 `study_plans` 加 `round_no/superseded_at`、删旧 `(user_id, local_date)` 唯一约束、换为 `(user_id, local_date, round_no)` 唯一 + 单当前计划部分唯一索引与两个 CHECK；见 [srs 换书设计稿 §2.6/§2.10](../../services/srs-service/design/srs-book-switch-reset-设计稿.md)）→ [202612242330__srs__vocab_checklist_states.sql](../../db/migrations/202612242330__srs__vocab_checklist_states.sql)（新用户词汇清单状态表，2026-12-24，见 §3.8）。202612190800 在同一个事务中先建两张回滚快照表再改表：`public.srs_unified_20261219_item_backup(id, state, kind)`（旧 item 五态/kind）与 `public.srs_unified_20261219_plan_backup(id, initial_review_count, initial_new_count)`（旧 plan 计数），都是同库同属主 `svc_srs`，无 FK，**只供 [docs/design/26 §4](../design/26-统一学习流程设计稿.md) 场景 A 回滚恢复，运行时绝不读写**。基线 [03-svc_srs.sql](../../db/baseline/03-svc_srs.sql) 同步为 **11 张表 = 9 张业务表 + 2 张回滚快照表**（2026-12-24 加入 `vocab_checklist_states`）；旧表/行都不删。上线前验证了“旧 baseline → 202612190800 → 新 baseline”与临时库回放，B 机已应用（见 [05 §1.24](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#124-统一学习流程-v3-上线与验收2026-12-19已部署)）。

> `202612242220` 删除旧唯一约束会让仍依赖 `ON CONFLICT(user_id, local_date)` 的旧 srs 二进制建计划失败；`SRS_BOOK_SWITCH_RESET_ENABLED=off` 只关闭 `/switch` 和新轮写入，**不能**替代发布兼容。必须按设计稿 §2.10：维护窗口停止旧写进程→执行 DDL→部署 round-aware 服务（flag off）→冒烟 `join`/`today`/`study/enter`→前端上线后开 flag；或按 expand（只加列/CHECK、部署 round-aware flag off）→ contract（确认旧实例退出后才删旧约束/建新约束）分两步。开关关闭时当前计划的轮次感知读取仍工作。

### 3.7 notebook_entries（v2 生词本扩展表，已建表并部署）

> **当前状态（2026-12-16）**：owner 批准 [srs 生词本设计稿](../historyDesign/services/srs-service/design/srs-notebook-设计稿.md) §2.2 后已实现。migration [202612161540__srs__add_notebook_entries.sql](../../db/migrations/202612161540__srs__add_notebook_entries.sql) 与 [svc_srs baseline](../../db/baseline/03-svc_srs.sql) 同步（2026-12-17 学习流程三表加入后为 8 张表；2026-12-19 统一流程加入 2 张回滚快照后为 10 张表；2026-12-24 加入 `vocab_checklist_states` 后为 11 张表，见 §3.5、§3.8；统一流程 v3 已于 2026-12-19 上线，见 [docs/core/05 §1.24](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#124-统一学习流程-v3-上线与验收2026-12-19已部署)）。B 机已迁移生词本，4 条生词本路由可用（[docs/core/05 §1.13](https://github.com/Taler97/retain-the-word/blob/cf8224d0c2447faf5354a6f0fc1cde70eb62062a/docs/05-progress.md#113-srs-service-生词本实现上线与真实数据验收2026-12-16)）。原 §3.7 的 v1 `word_id bigint` / `uk_user_word_active` 已作废。

| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint GENERATED BY DEFAULT AS IDENTITY PK | 内部行 id，不对外返回 |
| user_id | bigint NOT NULL | auth-service 验签后用户数值 `sub`；无跨库 FK |
| word_uid | varchar(32) NOT NULL | v2 词 UID（`w_` + 8 位数字）；应用校验，无跨库 FK |
| source | varchar(16) NOT NULL CHECK IN (srs, reading, manual) | 最近一次添加来源；无 enum 类型 |
| added_at | timestamp without time zone NOT NULL DEFAULT `(now() AT TIME ZONE 'UTC')` | UTC 语义；每次成功 add 刷新 |
| removed_at | timestamp without time zone NULL | UTC 语义的软删时间；NULL = active；重新 add 清空 |

约束：`PRIMARY KEY (id)`，`UNIQUE (user_id, word_uid)`，`CHECK (source IN ('srs','reading','manual'))`；属主 `svc_srs`。索引：`idx_ne_active (user_id, added_at DESC, word_uid DESC) WHERE removed_at IS NULL`、`idx_ne_active_source (user_id, source, added_at DESC, word_uid DESC) WHERE removed_at IS NULL`。

写入语义：add 按唯一键 `INSERT ... ON CONFLICT DO UPDATE` 原子 upsert（覆盖 `source`、刷新 `added_at`、清空 `removed_at`）；DELETE 只把 active 行的 `removed_at` 置当前 UTC，未命中也是成功；列表只取 active、按 `added_at DESC, word_uid DESC`。本表没有 `created_at`/`updated_at`（不套用 §0 的泛化约定）；不写 `user_words`/`review_records`/`daily_draws`，不写其他库。完整流程与回滚见设计稿 §2.2/§4。

### 3.8 vocab_checklist_states（新用户词汇清单，每用户至多一行，2026-12-24）

[设计稿 §2.4](../design/30-新用户词汇清单测试设计稿.md) 批准的表；owner 2026-12-24 明确同意数据层改动并授权实现。migration [202612242330__srs__vocab_checklist_states.sql](../../db/migrations/202612242330__srs__vocab_checklist_states.sql) 与 [svc_srs baseline](../../db/baseline/03-svc_srs.sql) 同步；不改任何旧表结构，恢复复用 `user_words`，无额外表。属主 `svc_srs`，无跨库 FK。

| 列 | 类型 | 说明 |
|---|---|---|
| user_id | bigint PRIMARY KEY | auth-service 验签后的数值 `sub`；一用户至多一行终态快照 |
| checklist_version | varchar(32) NOT NULL | 提交 / 完成时的清单版本（当前 `word-checklist-v1`）；终态后不随版本升级改写 |
| state | varchar(12) NOT NULL | 仅 `completed` / `skipped`（CHECK `vocab_checklist_states_state_check`）；`available` / `unavailable` 不落库 |
| book_uid | varchar(32) NOT NULL | 提交时的当前书 `b_…`；终态后换书不改写 |
| checked_word_ids | text[] NOT NULL DEFAULT `'{}'` | `completed` 时的勾选快照（顺序为提交顺序；集合幂等比较，顺序无关）；`skipped` 恒为空数组；恢复秒杀名单 ***不*** 改此列 |
| completed_at | timestamptz NULL | `completed` 时非空，`skipped` 时为空 |
| skipped_at | timestamptz NULL | `skipped` 时非空，`completed` 时为空 |
| updated_at | timestamptz NOT NULL DEFAULT now() | 首次写入时间（当前仅 INSERT，无更新路径） |

约束 `vocab_checklist_states_state_timestamps_check`：`completed` ⇔ `completed_at IS NOT NULL AND skipped_at IS NULL`；`skipped` ⇔ `skipped_at IS NOT NULL AND completed_at IS NULL AND cardinality(checked_word_ids) = 0`；同时校验 `state` 属于两值。索引仅主键 `user_id`；无外键（跨服务不 JOIN）。

写入语义：`GET /srs/word-checklist` 只读、无写入；`complete` 同一事务先 `pg_advisory_xact_lock((0x535253::bigint << 40) | user_id)`、重算资格与样本，再向本表 INSERT 一条 `completed` 并对每个勾选词写 `user_words` 跳过形态（`skipped_at=now`；与 `study/answer choice=instant` 共用同一 helper），任一失败整条回滚。`skip` 同锁只 INSERT 一条 `skipped`；同版本同书同状态重放 200 不改时间；`completed` 后同版本 + 同书 + 同一勾选集合（顺序无关）的 `complete` 重放只读回原结果、不重写 `user_words`（已恢复的词不会写回）。`restore` 不读写本表。`study/enter` 与本表相关操作共用同一个 per-user 事务锁。

---

## 4. svc_train（训练中心库）

### 4.1 fsrs_params_universal（P0，预置一套通用参数）
配置表：`param_set jsonb`（FSRS 权重数组 + desired_retention 等，见 [seeds/01](../../seeds/01_fsrs_params_universal.sql)）、`version`、`enabled_at`。

**参数是数据，不是代码常量**。换参数集 = 插入 `version + 1` 的新行，不覆盖旧行；`enabled_at` 即生效时间。
权威源与写者规则见 [07-fsrs-architecture.md](07-fsrs-architecture.md) §4。

### 4.2 training_tasks（P2）
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| user_id | bigint | |
| review_count / word_count / span_days | int | 训练时数据量 |
| status | varchar(16) | pending/running/done/failed |
| started_at / finished_at | timestamp | |
| holdout_rmse | double | 留出集预测误差 |
| baseline_rmse | double | 通用参数误差 |
| created_at | timestamp | |

### 4.3 user_fsrs_models（P2）
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| user_id | bigint UNIQUE | 每用户一套 |
| weights | json | 个性化权重 |
| is_active | bool | 是否启用 |
| trained_at | timestamp | |
| created_at / updated_at | timestamp | |

> **已知缺口（B-9）**：缺 `training_task_id` 和 `algorithm_version`。当前只能靠 `trained_at` 与 `training_tasks` 的时间近似匹配，无法精确回答"这版模型来自哪次训练"。
> 补列需要一次 migration，见 [db/README.md](../../db/README.md)。

---

## 5. svc_read（阅读服务库）

### 5.1 articles
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| article_uid | varchar(32) UNIQUE | |
| title | varchar(255) | |
| body_json | json | 段落→句子→词 token（预切分，标注 range 引用此结构） |
| word_count | int | |
| lemma_index | json | 词元→出现位置（算生词率用，可预计算） |
| level | varchar(16) | easy/moderate/challenging/hard |
| source | varchar(64) | builtin/imported |
| author | varchar(255) | 署名（作者/机构），可空 |
| source_url | text | 原始出处链接，可空 |
| license | varchar(64) | 许可标识（如 public-domain-us / CC-BY-SA-4.0），可空 |
| created_at / updated_at | timestamp | |

### 5.2 user_article_canvases（用户 × 文章，整列 JSON 覆盖写）
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| user_id | bigint | |
| article_id | bigint | |
| canvas_version | int | 乐观锁 |
| annotations | json | 全部标注（高亮/便签/连线/画笔） |
| view_state | json | 画布视图（缩放、平移） |
| updated_at | timestamp | |

索引：`uk_user_article` (user_id, article_id)。

### 5.3 reading_logs（P1，阅读行为埋点）
article_id, user_id, started_at, finished_at, lookup_count, new_word_rate_snapshot。

### 5.4 grammar_parse_cache（全局共享语法结果缓存）

| 列 | 类型 | 说明 |
|---|---|---|
| text_hash | varchar(64) | `text` 的 SHA-256 小写 hex；与 `parser_version` 组成复合 PK |
| parser_version | varchar(64) | 解析器 / 词表 / prompt / 结构 / 模型版本，当前 `grammar-v3` |
| result_json | jsonb | object；规范化后的 `{translation_zh, structure}` |
| created_at | timestamp without time zone | 默认 `now()`；无过期时间 |

约束：`(text_hash, parser_version)` 主键；CHECK 对象与 hash 格式。缓存不含用户、文章或位置，
不同用户可复用同一段文本的结果。合法结果覆盖坏缓存，LLM 失败不写本表。

### 5.5 user_article_grammar_items（L2 语法拆分，按用户 × 文章隔离）

| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint identity PK | 仅内部使用，不对外暴露 |
| item_id | varchar(64) UNIQUE | 对外 id，`g_` + 32 位小写 hex（每次插入随机生成） |
| user_id | bigint | 认证 token 的数值 `sub`；与 `article_id` 唯一确定当前用户的项 |
| article_id | bigint | 文章 FK；`ON DELETE CASCADE` |
| anchor | jsonb object | 选区 `{start:{para_idx,sentence_idx,offset}, end:{...}}` |
| anchor_hash | varchar(64) | `anchor` 规范化哈希；与 user/article 联合唯一 |
| text_hash | varchar(64) | 选区内 `text` 的 SHA-256 hex |
| parser_version | varchar(64) | 生成该结果的版本 |
| result_json | jsonb object | `{translation_zh, structure}` |
| created_at / updated_at | timestamp without time zone | `updated_at` 由触发器刷新 |

约束 / 索引：`uq_grammar_item_id (item_id)`、`uq_grammar_item_anchor (user_id, article_id, anchor_hash)`、
`idx_grammar_items_article (article_id)`、article FK。`item_id` 校验 `^g_[0-9a-f]{32}$`，hash 校验 64 位小写 hex，JSON 校验 object。
旧 `sentence_parse_cache` 占位不建表；v1 只有 L2，不建 L3。
当前 `grammar-v3` 不改表结构；旧的 `grammar-v2` 行按 `parser_version` / 结果校验淘汰并只计入 `stale_item_count`，不做迁移。

---

## 6. svc_stats（统计服务库）

> 2026-12-16 设计已合并（[stats-service 设计稿](../historyDesign/services/stats-service/design/stats-service-设计稿.md)）并已实现部署 P0。**P0 仅实时聚合，不读写 `svc_stats` 表，无 DDL/migration/baseline 变更**。下面 §6.1 是现存 baseline 的真实字段，不支撑当前 P0 API 口径，不得按旧注释写入。

### 6.1 daily_snapshots（已建，预留；P0 不读不写）

实际存在（[06-svc_stats.sql](../../db/baseline/06-svc_stats.sql)）：`id bigint identity PK`、`user_id bigint NOT NULL`、`snapshot_date date NOT NULL`、`new_learned integer NOT NULL DEFAULT 0`、`reviewed_count integer NOT NULL DEFAULT 0`、`correct_rate numeric(5,4) NULL`（CHECK 0..1）、`study_minutes integer NOT NULL DEFAULT 0`、`streak_days integer NOT NULL DEFAULT 0`、`reading_count integer NOT NULL DEFAULT 0`、`avg_new_word_rate numeric(6,4) NULL`（CHECK 0..1）、`created_at timestamp without time zone NOT NULL DEFAULT now()`。唯一索引 `uk_user_date (user_id, snapshot_date)`；无 `timezone`、无 `updated_at`。

- **P0 决定**：stats 只按 [docs/core/02 §7](02-api-contract.md#7-stats-service前缀-stats) 实时从 SRS 内部接口聚合，既不 SELECT 也不 INSERT/UPDATE `daily_snapshots`；B 机该表保持 0 行。自有 DB 仅用于 `/readyz` 的 `SELECT 1`。
- **为什么不能直接写**：`(user_id,snapshot_date)` 没有时区键，和前端 `X-User-TZ` 的本地日界矛盾；`study_minutes`、`reading_count`、`avg_new_word_rate` 无可信数据源，`DEFAULT 0 NOT NULL` 会把未测量写成 0；`correct_rate` 原注释没定义分母且与 API 已定口径未绑定；`created_at` 也不是重算时间。
- **将来**：真的有缓存需求且有数据源时，另写数据层 design（明确是否加 `timezone`/`updated_at`、改唯一键、如何淘汰/回填），附 migration 与可执行回滚并经 owner 同意与临时库回放后才动。不要先写这张空表再说。

### 6.2 review_forecast（P1，不建表）

P1 `/stats/review/forecast` 从 SRS `states/batch` 当前 `next_review_at` 实时分 7 个本地日桶；不落表，无列、索引、migration。字段契约见 docs/core/02 §7.4。

### 6.3 model_effect_comparison（P2，无表无契约）

原 docs/core/02 只留路径，当前 baseline 不建。SRS export 缺 `degraded` 标识、`fsrs_version` 恒 null、个性化模型未启用；等上游补齐后再设计，先不写空聚合。

**库边界**：`svc_stats.user_id` 语义是 auth 账户访问 token 中的数字 `sub`，只是其内部 bigint 键，不是 `svc_user.users.id`（该表已删除），不建跨库 FK。stats 不跨库直连其他服务，取数只经 HTTP。

---

## 7. P0 表清单

- 身份域：`svc_auth`：`accounts`、`auth_email_codes`、`auth_sessions`、`service_clients`；`svc_user`：`user_settings`
- 其余服务：以 v2 设计（[14-数据库设计v2.md](../historyDesign/14-数据库设计v2.md)、[15-v2-跨库改造.md](../historyDesign/15-v2-跨库改造.md)）与各服务 baseline 为准

## 8. 索引性能注意事项

- `user_words.idx_uw_due`：到期词高频扫描，必须命中；数据量大后按 user_id 分库分表
- `word_inflections.idx_form`：阅读每篇文章都要词元归一，命中决定生词率计算速度
- `review_records`：训练导出走时间范围扫描，`idx_rr_user_time` 覆盖；学习动作导出走 `study_attempts.idx_sa_user_time`；统一流程结算待结 attempt 走 partial index `idx_sa_pending (plan_id, created_at, id)`
- 所有对外查询走 `string_id`，内部 JOIN 走 bigint 主键
