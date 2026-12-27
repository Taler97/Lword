# srs-service 换书重置今日计划设计稿

> 状态：设计 PR #109 已合并（2026-12-24）；实现 PR #121 已合并（2026-12-25）；migration 尚未应用、尚未部署。方向已由 owner 于 2026-12-23 同意；正文中的“待评审”为设计期表述。
>
> 依据：[PRD](../../../docs/core/00-PRD.md)、[API 契约](../../../docs/core/02-api-contract.md)、[数据库 schema](../../../docs/core/03-db-schema.md)、[统一学习流程设计稿](../../../docs/design/26-统一学习流程设计稿.md)、[srs-service API](../API.md)、[进度看板](../../../docs/core/05-progress.md)。

## 0. 元信息

| 项 | 值 |
|---|---|
| 主题 | 当天换书：至多重开今日计划一次，旧轮归档而进度不丢 |
| 作者 | lead |
| 日期 | 2026-12-23 |
| 范围 | `srs-service`（`study_plans`、学习入口/动作及公开契约）；沿用 user-service 现有 `current_book_uid` 写入，不改 user-service；前端需接新入口并加确认 |
| 状态 | 设计 PR #109 已合并；实现 PR #121 已合并（2026-12-25）；migration 未应用、未部署 |
| 依据基线 | `origin/main` `cf8224d` |

## 1. 要解决什么问题

### 1.1 用户换了书，但当天还在做旧书的计划

2026-12-23 现场核对：用户当天已有一个 20 项的「中考」计划，随后把当前词书设成「考研」。`POST /srs/books/{book_id}/join` 只写 user-service 的 `current_book_uid`；下次 `POST /srs/study/enter` 在 [study.go](../internal/service/study.go) 的 `StudyEnter` 开头按 `(user_id, local_date)` 找到旧计划就立即返回，根本不读取新书。20 项全部来自旧书，5:3:2 的频段分布也正常，答题记录同样是旧计划产生的。**这不是词书分级或抽词错误，是“当天计划冻结”的旧规则。**

旧规则不是漏写：PRD 写的是「当天计划在 study/enter 冻结，中途改设置/换书不改旧计划」，API 契约和统一流程设计也这样规定。现在 owner 决定改变这条业务规则：

> 换书后立即用新书重开今日计划；不论今日旧计划是否完成，新计划从 0 开始；同一学习日再换书不重复重开，只影响之后的计划。

### 1.2 要一次解决的边界

1. **不能让用户白白丢进度。** 新一轮的 0/20 是“今天看哪一轮”的呈现；旧轮已经答过的 attempt、结算出的 review record、`user_words` 和连击/统计都不能删、不能回滚。旧轮没完成时，已有 pending 仍按原规则等午夜结算，未答项不能伪造成完成。
2. **不能让换书变成无限刷题。** 同一学习日最多两轮：原来的第一轮，加一次换书产生的第二轮。后续再换书只改当前词书偏好，不能产生第三轮；只有真的建成第二轮才消耗这次机会。
3. **不能改坏正在作答的请求。** 换书和 answer/next 并发时必须串行化：要么旧轮的动作先提交并保留，要么换书先成立后该请求因“不是当前计划”被拒；不能把旧轮答案记到新轮，也不能让两轮同时是当前计划。
4. **同一学习日不能靠时区多拿一次重置。** 轮次绑定 `(user_id, local_date)`，新轮沿用被替换计划的 `local_date` 和 `timezone` 快照，不用请求的 `X-User-TZ` 重新起一天；`round_no=2` 是机会已用的唯一事实。`X-User-TZ` 决定“今天”的口径沿用到今天，改头得到另一 `local_date` 属于另一学习日（既有日界规则，不在本设计内改动）。
5. **要个清楚、可确认、可逐步上线的入口。** 旧客户端不能因为后端先发布就突然丢失进度。

## 2. 方案

### 2.1 名词与判定顺序

- **当天计划**：沿用现有 `StudyToday`/`StudyEnter` 按 `X-User-TZ` 定位的当天，以及其 `local_date`。
- **当前计划**：指定 `local_date` 下 `study_plans.superseded_at IS NULL` 的那一行；同一 `(user_id, local_date)` 最多一行。后文的“当前计划”都指当天的这一行，其他日期的历史行不在这个集合里。
- **第 1 轮 / 第 2 轮**：当天正常建出的计划是 `round_no=1`；换书重开出的计划是 `round_no=2`。第 2 轮存在即说明当天重置机会已用，不另设“已用”标记。
- **同书**：`target book_id == 当前计划.book_uid`，不是和 `current_book_uid` 比较。`current_book_uid` 可能已被旧的 join 或设置接口改过；只认计划快照，失败重试才不会误判。

| 调用换书入口前的状态 | 目标书 | 结果 | `today_plan_action` |
|---|---|---|---|
| 没有有效当天计划 | 任意合法书 | 只设当前书，不建计划；之后 `study/enter` 按现有流程建第 1 轮 | `no_plan` |
| 当前计划 `round_no=1` | 与计划的 `book_uid` 相同 | 不改计划、不耗机会 | `same_book` |
| 当前计划 `round_no=1` | 与计划的 `book_uid` 不同 | 建第 2 轮；旧轮归档 | `reset_created` |
| 当前计划 `round_no=2` | 与计划的 `book_uid` 相同 | 不改计划 | `same_book` |
| 当前计划 `round_no=2` | 与计划的 `book_uid` 不同 | 只把 `current_book_uid` 设为目标书，今天仍看第 2 轮 | `already_reset` |

“有效当天计划”还要求 `domain.LocalDate(now, 计划.timezone) == 计划.local_date`。请求的 `X-User-TZ` 只能帮助找到当天的计划，不能把一份已跨日的计划重新变成今天的计划来重置。

这里只保证**同一个 `local_date`** 不会因换头时区出现第三轮；它不承诺修复“客户端可改 `X-User-TZ` 从而提前进入另一学习日”的既有日界行为，后者需单独评估。

### 2.2 新入口与接口契约

**不改 `POST /srs/books/{book_id}/join` 的旧行为**（仍是加入/设为当前书，不建计划、不重置今日计划）。已有调用可能来自旧前端、设置页或首次选书；如果直接把重置塞进 join，后端先上线就会让旧客户端在没有确认的情况下清掉用户正在做的计划。

新增一个明确的动作入口：

```http
POST /srs/books/{book_id}/switch
Authorization: Bearer <user access token>
X-User-TZ: Asia/Shanghai
```

请求无业务字段（空 body 或 `{}`）。鉴权、非法/不存在 `book_id` 的错误沿用 join。成功统一为 `200`（包括保持原计划、机会已用、没有计划这些幂等结果），`data` 保持 join 已有的书信息字段，并新增：

- `today_plan_action`：上表的 `no_plan | same_book | reset_created | already_reset`；`reset_created` 只会在本次真的插入第 2 轮时为真。
- `study`：调用后该用户当前 `StudyView`，与 `GET /srs/today` 同形。

`StudyView` 新增两个字段（所有返回 StudyView 的接口一致）：

```json
{
  "has_plan": true,
  "plan_uid": "4f5d2b8e-06dc-4bc2-a3c0-0a3d7f6e9b11",
  "local_date": "2026-12-23",
  "timezone": "Asia/Shanghai",
  "book_uid": "b_ky",
  "round_no": 2,
  "planned_n": 20,
  "total_items": 20,
  "answered_count": 0,
  "closed": false,
  "timing": { "answer_limit_ms": 10000, "known_easy_before_ms": 2000, "known_good_before_ms": 5000 },
  "current_head": { "word_id": "w_00000042", "phase": "answer" }
}
```

- 有计划时 `book_uid` 为该计划快照的 `book_uid`，`round_no` 为 1 或 2；无计划时两者都为 `null`，其它字段保持现有零值口径。
- **前端不能再拿当前词书来推断今日计划是哪本书**：首页、学习页和切换确认都要用 `StudyView.book_uid` 标明“今日计划来自哪本”。这样第 2 轮后再换书导致 `current_book_uid != 今日计划书` 时，页面不会自相矛盾。
- **确认**：`has_plan && round_no == 1 && target != book_uid` 时，前端必须先说明“今日当前进度 x/y 将切到新一轮 0/N；旧学习记录仍保留；今天不能再重置第二次”，用户确认后才调用 `/switch`。`round_no == 2 && target != book_uid` 时只能提示“今天已重置过，换书明天生效”，不承诺重开。取消时不发请求。服务端无法证明用户点过确认框，所以确认是前端契约的一部分。
- 前端用响应的 `study` 替换本地状态；网络失败时先 `GET /srs/today`，因为后端可能已提交换书或重置。请求本身可安全重试：成功后再次调用不会产生第 3 轮。

### 2.3 重置的执行顺序

1. 验证登录用户、解析并验证目标书（沿用 join 的 `resolveBook`/词书存在性校验）。非法目标不改任何状态。
2. 先把 user-service 的 `current_book_uid` 写成目标书，并用现有 join 的读回方式确认。**这一步失败就不尝试重置计划。** 只有书切成功后才可能动计划。
3. 按现有当天定位读取当前计划，并套用 2.1 的有效日检查。按判定表直接返回 `no_plan`、`same_book`、`already_reset`，**这些分支不调用抽词，也不写计划**。
4. 仅当 `round_no=1` 且目标不同：开启一个事务，按 `user_id + local_date + superseded_at IS NULL` 锁定这一行的当前计划（`SELECT ... FOR UPDATE`）；拿到锁后重新确认它仍是当前计划、仍是第 1 轮、目标仍不同。等锁期间别人可能已完成重置或作答。若 `FOR UPDATE` 因并发提交换行后不再返回旧行，就按该日重新读取当前有效计划（此时通常已是第 2 轮），按判定表返回 `already_reset` / `same_book`（或重新决定能否重开），不能落回 `no_plan` 或 500。
5. 在锁内按第 2.4 节的规则抽词，然后**同一事务**把旧计划的 `superseded_at` 设为当前时间，插入新计划（`round_no=2`、新 `plan_uid`、`superseded_at IS NULL`）和它的 `study_plan_items`。新计划项全部 `waiting_answer`，`queue_rank` 1..total_items。提交后才返回 `reset_created`。
6. 任何一步失败都回滚事务：旧计划仍是当前计划，没有第 2 轮、没有半份 items。目标书可能已经在第 2 步写成新书，这时用户重试同一目标书，判定仍看“当前计划.book_uid != target”，所以能再次尝试；不会因为当前书已等于目标而把失败当成“同书已用”。

如果第 2 步成功后、事务提交前进程失败，最坏只是当前书已变、今天仍是旧计划；再次调用 `/switch` 即可补上。如果事务已提交但响应丢失，重试会得到 `already_reset` 和已提交的 `study`，不会再来一轮。**不能用跨库事务把两个系统绑在一起。**

并发下两个不同目标同时走 `/switch`：行锁让二者的重置段串行；后拿到锁的请求看到 `round_no=2`，走 `already_reset`，不报 500。唯一约束是最后一道兜底。若唯一约束冲突，回滚本事务并读取胜出的当前计划返回其 StudyView。`current_book_uid` 的最后一次成功写入可能来自另一个并发请求；产品接受这种极窄的“最后活跃设置”差异，但**当天永远只有一条当前计划、最多两轮**。

### 2.4 新轮抽什么、用什么数

- 新计划 `book_uid=target`，`local_date`、`timezone` **从被替换的计划复制**，不从当前 `X-User-TZ` 重算。到次日再按正常流程建新一天的第 1 轮。
- `planned_n` 取触发时设置里的 `daily_remember_limit`，并按 StudyEnter 同样 clamp 到 5..50；旧轮的 `planned_n` 不变。若用户此前把 N 改过，新轮用当前 N，不拿旧轮快照硬套。`total_items` 仍可小于 `planned_n`，候选不足就不补抽；0 项也按现有 `StudyView` 口径呈现。
- 选词复用 StudyEnter 的同一套算法和共享函数：到期的复习词优先，余量按 5:3:2 分层抽未学新词，确定性 seed 用 `(user_id, local_date, target book_uid, study-v2)`；排除已学、已 skipped、以及**所有未结算的普通作答词**（`StudyUnavailableWordUIDs` 本来就跨书生效）。新轮不能把旧轮还没结算的词再抽一遍，也不能借换书提前提交旧 pending。
- 和 StudyEnter 一样，复习候选不按 `book_uid` 过滤且先占名额；`book_uid=target` 指新词来源和结算归属，不表示新轮每一项都来自新书。旧轮 `waiting_answer` 的未答词不是已学、也不是 pending attempt，不在排除集内；若与新书重叠，按正常抽词规则仍可再次被抽到。

 旧轮仍 `waiting_answer` 的项只表示没有作答，不能为了“不重复”把它改写成 done 或 skipped。
- 重置截点用旧计划快照时区的下一当地日 00:00，而不是新请求头的时区。复用现有 `StudyReviewCandidates` 的到期口径。
- **换书不调用 `train/fsrs/compute-batch`。** 新轮没有答案，就没有可结算的批；旧轮的 pending 继续按现有“最后一条 answer 立即结算 / 午夜结算器 / enter 到期补结”的路径处理。

`StudyEnter` 仍不重置：它在 [study.go](../internal/service/study.go) 找到当前计划就直接返回，哪怕 `current_book_uid` 和计划的 `book_uid` 不同。只有新 `/switch` 能创建第 2 轮；`GET /srs/today` 仍只读。

### 2.5 旧轮与待结算记录

换书只给旧计划写 `superseded_at`（已有 `updated_at` 触发器会更新它），**不改**旧计划的 `closed`、items 状态、`study_attempts`、`review_records` 或 `user_words`。它从“当前学习视图”退出，但整段历史留在原表。

- 旧轮已全部完成：最后一条 answer 的事务已经结算过，其记录全部保留；重置只是另建第 2 轮，所以用户看到 0/N，统计里当天仍有两轮的真实作答。
- 旧轮只完成一部分或停在 `showing_detail`：已答的普通项仍是 pending，秒了仍是 skipped；未答项仍是 `waiting_answer`，不能伪造成 done。午夜结算器按旧计划自己的 `book_uid`、`timezone`、attempt 时间和原 plan_id 结算；`ListDueStudyPlans` 必须继续扫描到 `superseded_at IS NOT NULL` 的计划。原 `settlePendingAttempts` 用 `p.BookUID` 的做法不用改。
- 旧计划归档后，普通 answer/next 只能操作当前（第 2 轮）计划；拿旧词或旧 `showing_detail` 来答返回现有 409。已经成功的 `operation_id` 同载荷重放仍走现有幂等路径，返回当前最新 StudyView，不重复写 attempt、不因归档改判失败。
- 秒了、到期/首评次日重来、FSRS 结算、连击规则都不变；换书重开只改变今天显示哪一轮，不清理任何记忆数据。

### 2.6 数据模型与约束

只改 `study_plans`，不动 `study_plan_items`、`study_attempts`、`review_records`、`user_words` 的结构。目标形态（实现 PR 才落 migration 与 baseline，且按 AGENTS 先取数据层明确同意）：

```sql
ALTER TABLE public.study_plans
  ADD COLUMN round_no smallint NOT NULL DEFAULT 1,
  ADD COLUMN superseded_at timestamptz;

ALTER TABLE public.study_plans DROP CONSTRAINT study_plans_user_local_date_key;
ALTER TABLE public.study_plans ADD CONSTRAINT study_plans_user_local_date_round_no_key
  UNIQUE (user_id, local_date, round_no);
CREATE UNIQUE INDEX study_plans_one_active_user_date_idx
  ON public.study_plans (user_id, local_date) WHERE superseded_at IS NULL;
ALTER TABLE public.study_plans ADD CONSTRAINT study_plans_round_no_check
  CHECK (round_no BETWEEN 1 AND 2);
ALTER TABLE public.study_plans ADD CONSTRAINT study_plans_round2_active_check
  CHECK (round_no = 1 OR superseded_at IS NULL);
```

- 已有计划全部是第 1 轮、当前有效，靠默认值即可，不改旧历史数据。
- 不变量：同一用户/地方日最多两行；最多一行 `superseded_at IS NULL`；第 2 轮不能归档（没有第 3 轮），因此第 2 轮存在就等于机会已用；第 2 轮缺位且旧轮没被替换是失败回滚的结果，可重试。
- `GetStudyPlan`、`LockStudyPlan` 以及所有取当天计划的查询都改为只取 `superseded_at IS NULL` 的行；到期结算列表反而必须取全部轮次。`ListDueStudyPlans` 按 plan 分别结算，两轮各自的 pending 不混批。
- 现有 `InsertStudyPlan` 的 `ON CONFLICT(user_id, local_date)` 依赖本稿要删掉的旧唯一约束；迁移后它不再能推断索引。实现必须同步改成新约束可用的写入方式（例如按 `(user_id, local_date, round_no)` 的冲突目标；若要做 §2.10 的零停机扩缩容，则需用不依赖旧目标的写法，如不带目标的 `ON CONFLICT DO NOTHING` 并在冲突后读当前行）。
- 保留现有 `plan_uid` 的对外标识：新轮生成新 UUID；旧轮 `plan_uid` 不变。对外不暴露自增 `id`。

### 2.7 为什么是“第二轮”而不是清空旧计划

| 方案 | 结论 | 原因 |
|---|---|---|
| 直接把归到旧计划下的 attempt 删掉或改 plan_id | 否 | 破坏审计、review_record 外键与历史；`user_words` 是跨计划聚合，没法安全回滚。pending 删除还会让已答用户丢失已经得到的记忆状态。 |
| 新增“换书一次”标记在 settings 或单独表 | 否 | 会产生两处事实；第 2 轮行本身就是可冲突仲裁的凭据。只在执行中写标记还会出现标了已用却没计划的结果。 |
| 修改 join 使其自动重置 | 否 | 旧调用方会在没确认时清掉今日进度；首次选书、设置页也走 join。用新的 `/switch` 把意图和兼容性分开。 |
| 在 `study/enter` 发现当前书不同就重置 | 否 | enter 是恢复当前计划的入口，重复调用会意外重置；且不满足用户确认。 |
| 先保持旧规则，只改文案 | 否 | 这正是用户反馈的问题，owner 已决定改变。 |
| 多个换书轮次 | 否 | 把每日任务从最多 N 变成无限；“只重置一次”是 owner 明确约束。 |

**不做**：不改 FSRS、completions、5:3:2 频段、lemma 去重、秒了永久退出、N 的取值范围（5..50）；不做手动清空/重置按钮、不做跨日改计划或恢复旧轮、不删历史、不改每日统计归属、不改时区日界定义。

### 2.8 这一版的产品口径变化

这是对已确认的“每日最多 N 项、当天计划冻结”规则的**真实变更**，不能只当实现细节：一个学习日完成第 1 轮后再换书，最多可做两轮；每轮 `planned_n` 各取自己的快照，最多 50，所以一天的上限从 N 变成 2 轮（每轮仍不超过 N，绝对值最多 100 项）。不换书、同书切换、没有当天计划、第 2 轮后换书都不增加一轮。

还有两个必须统一口径的旧文案：PRD 的「每天固定最多 N 项」与「中途换书不改旧计划」；`StudyEnter` 的「改书不改计划」仍成立，但需补一句「换书重开只走 `/switch`，每学习日至多一次」。这些文档在实现 PR 同步更新，本 PR 只交设计。

### 2.9 滥用面与限流

- 同一 `local_date` 的重置机会是数据库约束保证的：`round_no ∈ (1,2)` + `(user_id, local_date, round_no)` 唯一 + 当前计划部分唯一索引。并发或重试都不能在这个日期制造第三轮。
- 只有命中 `round_no=1 && target != book_uid` 的事务才允许调用 word-service 取频段、写计划。命中 `same_book` / `already_reset` / `no_plan` 时必须早返回，不能先造候选再丢弃；这样重复换书不会再触发 7k 词级别查重（`wordBandsBatchLimit=4096`）的放大。换书也不触发 compute-batch，旧 pending 仍只有原来那几个入口能结算。
- 但 `/srs` 现在没有限流（网关 `limit_req` 只保护登录/注册；`/srs` 只是 `proxy_pass`）。重复调用仍会打 user-service 的设置读写，也会放大任何依赖。**这是既有风险，不能宣称被本设计解决。** 上线 `/switch` 前还必须补上已认证用户级限流（网关或服务中间件，阈值和归属另评）；最低验收是“没有重置资格时零 word-service 频段访问、零计划写入”。

### 2.10 发布顺序：开关不能代替兼容性

删除 `study_plans_user_local_date_key` 是破坏旧二进制的 schema 变更。旧版 `Repo.InsertStudyPlan` 的 `INSERT ... ON CONFLICT(user_id, local_date) DO NOTHING` 依赖这条唯一约束才能推断，迁移后新建第 1 轮会报错；旧版按日期取计划，一旦当天有两轮也会选错或不确定。所以 `SRS_BOOK_SWITCH_RESET_ENABLED=off` 只能关闭新入口，**不能代替发布兼容性**。

- **维护窗口（简单）**：停止 srs 写入并确认旧进程已退出 → 执行 DDL（§2.6）→ 部署识别轮次的 srs，flag off → 冒烟 `join` / `today` / `study/enter` → 上前端确认与新字段 → 开 flag → 验证 `/switch`。
- **零停机 expand/contract**：① 先只加 `round_no`、`superseded_at` 与 CHECK，暂不删旧唯一约束；部署 round-aware、flag off 的版本，其建计划写入不能依赖旧冲突目标（例如不带目标的 `ON CONFLICT DO NOTHING`，冲突后读当前计划，或用 user/date 锁 + 检查后插入）；确认所有实例都换了。② 再删旧唯一约束并建新唯一约束和部分唯一索引；此时已没有旧二进制。③ 前端上线确认与展示后，才开 flag。
- 开 flag 的硬门槛：旧二进制均已退出、目标 DDL 已完成、两种 schema 状态的 `study/enter` 回归通过。回退只需关 flag（保留 round-aware 代码）；已经产生第 2 轮时不能退回旧二进制，见 §4。

## 3. 影响面

| 维度 | 影响 |
|---|---|
| 表 / 列 | 只改 `study_plans`：加 `round_no`、`superseded_at`，替换唯一约束并加部分唯一索引 / CHECK。`study_plan_items`、`study_attempts` 等表结构不动。 |
| 接口 | 新增 `POST /srs/books/{book_id}/switch`；`StudyView` 新增 `book_uid`、`round_no`（向后兼容的增字段）；旧 `/join` 行为不变。`/today`、`/study/enter`、`/study/answer`、`/study/next` 的数据形状共用 StudyView，语义更新为返回**当前轮**。 |
| 服务 | srs-service 改 repo 查询、StudyEnter 抽取共享建计划函数、新增 switch handler/service；user-service 只接收现有的 `set current book` 调用，无新接口。前端要切到 `/switch`、做确认、用 StudyView 的 book_uid/round_no 展示。stats 继续读 attempts，不改。 |
| 已存数据 | 存量 `study_plans` 默认 `round_no=1`、`superseded_at=NULL`；不重写旧计划/答案/记录。迁移需回放 baseline→临时空库验证，再按数据层审批执行。 |
| 文档 | [PRD](../../../docs/core/00-PRD.md) 的 N 上限与冻结句；[02 API 契约](../../../docs/core/02-api-contract.md) 的 switch、StudyView 字段和 enter/join 说明；[03 DB schema](../../../docs/core/03-db-schema.md)；[26 统一学习流程](../../../docs/design/26-统一学习流程设计稿.md) 的 D14/冻结引用；[22 旧流程设计](../../../docs/historyDesign/22-v2学习流程-后端落地设计稿.md) 加被替代指针；[srs API](../API.md)、[srs README](../README.md)、[05 进度](../../../docs/core/05-progress.md)。 |
| 兼容 / 发布 | `/switch` 是新增路由，旧前端不调用就不受影响；后端先发，前端随后接。srs-service 实现加布尔开关（如 `SRS_BOOK_SWITCH_RESET_ENABLED`，默认关），关闭时不注册路由、不能创建第 2 轮，但读取已有轮次的代码仍能工作。**开关不解决删旧唯一约束会让旧二进制的 `ON CONFLICT(user_id, local_date)` 失效的问题**，必须按 §2.10 的顺序发布。 |

## 4. 回滚方式

1. **尚未产生第 2 轮**：关开关并回退前端。要通过 schema 回到单计划结构，须在维护窗口先停 srs 写流量、确认旧进程未运行，再执行下面的 schema 回滚，之后才能把服务退回引入 `/switch` 之前的提交；不能在仍跑旧二进制时保留新 schema。
2. **已经产生第 2 轮**：不要直接回退到旧二进制的 `study_plans` 查询——旧查询按 `(user_id, local_date)` 取唯一一行，遇到两行结果不确定。此时关掉 `SRS_BOOK_SWITCH_RESET_ENABLED`、回退前端调用即可；**带轮次理解的代码保留**，当前计划、`GET today`、明日计划仍能工作。数据不回滚、不删第 2 轮。
3. **只有确认没有任何第 2 轮/归档行**，才可执行下面的 schema 回滚；这是一次性 SQL，不是常规清理：

```sql
BEGIN;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM public.study_plans WHERE round_no = 2 OR superseded_at IS NOT NULL) THEN
    RAISE EXCEPTION '尚有两轮数据，禁止回滚到单计划结构';
  END IF;
END $$;
DROP INDEX study_plans_one_active_user_date_idx;
ALTER TABLE public.study_plans DROP CONSTRAINT study_plans_user_local_date_round_no_key;
ALTER TABLE public.study_plans DROP CONSTRAINT study_plans_round_no_check;
ALTER TABLE public.study_plans DROP CONSTRAINT study_plans_round2_active_check;
ALTER TABLE public.study_plans DROP COLUMN superseded_at;
ALTER TABLE public.study_plans DROP COLUMN round_no;
ALTER TABLE public.study_plans ADD CONSTRAINT study_plans_user_local_date_key UNIQUE (user_id, local_date);
COMMIT;
```

永远不能以“回滚”为由删除第 2 轮的 attempts/review_records 或把已结算的 `user_words` 改回去。那需要单独的数据修复设计，不能塞进回滚 SQL。

## 5. 验收标准

以下用假时钟 + 真 PostgreSQL 的 service 集成测试（沿用现有 study 集成测试骨架）；并发用例用两个独立连接。

| 检查项 | 标准 | 怎么验 |
|---|---|---|
| A1 旧行为 | `/join` 仍只设当前书，不建计划、不重置；`GET today` 只读；`study/enter` 即使当前书与计划不同也返回当前计划。 | 现有回归用例 + 新增 join/enter 用例。 |
| A2 首次换书重开 | 第 1 轮无论 0 完成、部分完成、全完成，`/switch` 到另一本书都建第 2 轮：新 plan_uid、`round_no=2`、`book_uid=target`、`answered_count=0`、旧轮 `superseded_at` 非空；`total_items>0` 时 `closed=false`，零项仍按现有口径 `closed=true`。 | 固定时钟，比较计划行、StudyView 与 items 的 `waiting_answer`。 |
| A3 旧进度不丢 | 旧轮 items/attempts/review_records/user_words 逐列不变；旧轮未答不置 done，不新增旧轮 attempt；新轮不重复抽旧轮 learned/skipped/未结算普通作答（pending）词；旧轮 `waiting_answer` 仍只是未作答、并非已学或 skipped。 | 切前切后快照、SQL 计数、shared candidate 集断言。 |
| A4 旧 pending 结算 | 换书本身不调 compute；旧轮部分完成的 pending 次日 00:00 仍只结算一次，且用旧轮 `book_uid/timezone`；第 2 轮 pending 另按自己的 plan 结算，批次不混合。 | 注入 compute 记录、时钟过午夜、核对每条 review_record 的 plan/词书归属。 |
| A5 只重置一次 | 第 2 轮后换到第三本或换回：`already_reset` / `same_book`，没有第三行、没有新 plan_uid；`current_book_uid` 可改；次日新建的是 `round_no=1`。 | 连调 `/switch` + 查询 count、current setting、隔日时钟。 |
| A6 不耗机会的分支 | 没有计划、同书切换都不建轮次且不消耗。没有计划时 switch 后 `enter` 建目标的第 1 轮；之后切到另一书仍能建第 2 轮。 | 状态×操作矩阵。 |
| A7 失败可重试 | word-service 故障时回滚：旧轮仍当前、无 `superseded_at`、无 round 2；设置已成功的场景下重试同一目标能成功；事务已提交后的重试得 `already_reset`，不产生第 3 行。 | 可注入 failer、重试调用、SQL 断言。 |
| A8 并发正确 | 并发 answer/next 与 switch：要么旧动作先提交并留在旧轮，要么旧动作 409 且不写；同一时刻仅一行当前计划；两个并发 switch 最多一个 round2，输家不 500；约束拒绝第 3 轮/第二个当前计划。 | 两连接并发、唯一约束直接插入测试。 |
| A9 同一 local_date 不因时区加轮 | 第 2 轮 local_date/timezone 与旧轮逐字相同；改 `X-User-TZ` 后再切不会对同一 `(user_id,local_date)` 建第三轮，也不会把已跨日计划重置；换书不改变日界规则，也不承诺修复既有换头换日行为。 | 假时钟 + 不同头；查询行数与快照字段。 |
| A10 N 口径 | 第 2 轮 `planned_n` 取触发时已 clamp 的当前设置 N；旧 `planned_n` 不变；`total_items < planned_n` 不补；一天最多两轮、绝对值不超过 100。 | 改设置前后、候选不足 fixture。 |
| A11 接口约定 | switch 四个 action 与上表一致；成功 data 有 `today_plan_action` 和 `study`；StudyView 的 `book_uid/round_no` 无计划为 null；`/switch` 不调 compute；`already_reset/no_plan/same_book` 不触发 word-service 频段访问。 | httptest 结构断言 + fake dependency 计数。 |
| A12 数据层 | 迁移前存量都成为 `round_no=1`、当前有效；DDL 回放约束正确，旧唯一约束已移除；baseline 与新 migration 一致。 | baseline→migration 临时库回放 + 约束负例。 |
| A13 前端确认 | 仅 `round_no=1` 且目标不同弹确认并显示进度；取消不发请求；`round_no=2` 明示今天不再重开；页面用 `StudyView.book_uid`，不拿当前书冒充今日计划。 | 前端评审用例/截图。 |
| A14 发布兼容 | 旧二进制仍在运行时，新 schema 的旧唯一约束不能先删除、`/switch` 不能开启；按 §2.10 维护窗口或 expand/contract 完成后，旧 schema 下 round-aware 二进制的 `study/enter` 仍能建第 1 轮，新 schema 下旧 `ON CONFLICT(user_id, local_date)` 已无调用。 | 部署清单 + 两种 schema 状态的 enter 回归；发布期间进程版本清单。 |

### 提 PR 时的自查

- [x] 只改了文档，没有代码 / SQL 文件 / seed（文中的 DDL 是评审目标形态，未落 migration）
- [x] 五节都填了，回滚方式不空
- [x] 影响面里没有漏掉 user-service / 前端 / 网关限流
- [x] 文档内相对链接可达
- [x] 没有口令、公网 IP、主机名
