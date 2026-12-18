# srs-service「秒了」新词快捷动作设计稿

> 状态：**待评审**（仅设计文档，未获批准）。本文不授权实现，也未修改契约、DDL、代码或部署；owner 批准后另开实现 PR。
>
> 依据：[PRD](../../../docs/00-PRD.md) §3.2–§3.4、§7；[学习流程 v2](../../../docs/20-学习流程设计稿.md) §2；[v2 后端落地设计稿](../../../docs/22-v2学习流程-后端落地设计稿.md) §2.3；[API 契约](../../../docs/02-api-contract.md)「学习动作」；[DB schema](../../../docs/03-db-schema.md)；[进度看板](../../../docs/05-progress.md) §1.19。

## 0. 元信息

| 项 | 值 |
|---|---|
| 主题 | 今日学习流新词「秒了」：用户声明已经会时，一步结束该新词并写入初始 FSRS 状态 |
| 作者 | lead |
| 日期 | 2026-12-18 |
| 范围 | 单服务 `srs-service`：新增一个 `study` 写路由和对应状态转换；统计、user、word、read 不新增改动 |
| 状态 | 待评审；D1–D8、Q1–Q4 待 owner 拍板 |
| 依据基线 | `origin/main` `f30dc82`（v2 学习流程代码已合入） |

## 1. 要解决什么问题

### 1.1 现状

v2 今日计划里，一条 `kind=new` 的计划项要依次经过：

1. `waiting_learn`：看学习卡，点「学完了，稍后回忆」→ `waiting_recall`，回到队尾；
2. 等到该词再到队首，点「显示答案」后从 `again / hard / good` 里选一档；
3. 只有 `hard/good` 才 `done_remembered`，并写初始 FSRS 状态。

四六级词书里有些词用户在初高中已经掌握。即使如此，今天仍必须走完「学完 → 等到队尾 → 首次回忆 → 三档自评」；要么重复走两步，要么把「已经会」误填成 `again`（这表示没想起，还会写负向的初始状态），都没有合适动作。`first_recall` 明确不存在 `easy`，也不是缺一个评分档。

### 1.2 证据与边界

- 现行学习动作只有 `learn-complete` 和 `grade`：`waiting_learn` 只能先 `learn-complete` 到 `waiting_recall`；`grade` 只接受 `waiting_review` / `waiting_recall`。见 [02 API 契约](../../../docs/02-api-contract.md)「学习动作」。
- 旧的 `POST /srs/skip/{word_id}` 已退役；[v2 后端落地设计稿](../../../docs/22-v2学习流程-后端落地设计稿.md) §2.3、§5.3 明确没有把它映射成 `again`，因为 v2 流程没有定义 `skip` 对 N 和 FSRS 的影响。旧 `skipped_at` 数据与旧 `user_words` 行保留，但本设计**不复用**。
- 目前没有上线埋点或真实用户占比。痛点来自需求方描述（四六级词书中有初高中已经会的词），本稿不编造数量。
- **文档冲突，只报告，不在本 PR 改**：[PRD §3.1](../../../docs/00-PRD.md) 仍有「跳过词计入已见、不再抽到」，根 [README](../../../README.md) 第 17 行仍写可以跳过；这与 [学习流程 v2](../../../docs/20-学习流程设计稿.md)、[v2 后端落地设计稿](../../../docs/22-v2学习流程-后端落地设计稿.md) 的「skip 已下线」冲突。本设计既不恢复 skip，也不顺手改这些旧句；需要 owner 另行确认清理。

### 1.3 目标

让用户在确定「这个词我已经会」时，用**一次点击**结束这一条新词，而不是先学一遍；同时不歪曲已有评分证据，不新增第二套调度，不打乱今日固定计划。

## 2. 方案

### 2.1 主方案（建议）

新增一个 `waiting_learn` 专用的复合写动作「秒了」。它**等价于该词执行 `learn-complete` 后再按 `first_recall` 提交 `good` 的全部学习结果**，只是省掉两步和等待队尾；落库仍是一条普通 `first_recall` / `good` 记录。

| 编号 | 建议决定 | 说明 |
|---|---|---|
| D1 | 只对**今日计划当前队首**、`kind=new` 且 `state=waiting_learn` 的词开放 | 接受请求必须由服务端校验队首；不接受非队首、`waiting_recall`、`waiting_review`。`waiting_recall` 已有的「直接想起」就是原路径，V1 不重复加按钮。 |
| D2 | 「秒了」结束该新词：计划项直接 `done_remembered`，不进入也不经过 `waiting_recall`；不写 `learn` attempt | 与正常走完「学完 → 直接想起」的最终状态一致。队列按其余 `waiting_*` 的最小 `queue_rank` 继续，不重排队列。 |
| D3 | 视为一次 **`first_recall` / `good`** 的初始评分；`state_before=null`，`hint_level=none` | 调现有 train `compute` 只算 `S0/D0`；`next_review_at` 固定为该计划时区的**下一当地日 00:00**（不采用 compute 的首次 interval，也不新增 `easy`）。`user_words` 的初始状态与普通首评 `good` 相同。 |
| D4 | 计今日已记住 **+1**，占 `planned_n` 一个名额；不补抽、不改 `initial_new_count` | `remembered_count` 只数 `done_remembered`。若达到 N 或没有 waiting 项则按现行规则关闭；不返还名额，也不额外抽词。 |
| D5 | 账本落一条 `study_attempts(stage=first_recall, rating=good, review_record_id=…)` 和一条 `review_records`；不新增 stage、rating、计划项 state | 不新增可区分「秒了」与普通 `first_recall/good` 的来源字段。`attempt` 的幂等身份仍由 plan + word + stage + 有效 rating 判定；同一 `operation_id` 重放返回最新 `StudyView`，同 id 用于其他词/阶段/评分 → `409/10002`。 |
| D6 | 新增 `POST /srs/study/quick-known`，请求 `{word_uid, operation_id}`，成功 `data` 仍是现有 `StudyView` | 不新增响应字段。错误语义沿用现有学习动作：参数/UUID 非法 → 400/10001；无计划、已关闭、旧当地日、队首不符或不是 `waiting_learn`、operation 冲突 → 409/10002；compute 不可用 → 503/90002。 |
| D7 | 统计口径不变：这条记录照现行 `first_recall/good` 计 `new_learned`，不计 `reviewed_count`；连续天按任一已接受 attempt 计 | `GET /srs/internal/study-attempts/export` 字段不变，stats-service 无需改代码。`mastery` 仍只是展示标签。 |
| D8 | V1 不做：永久跳过、`easy`、批量「全部秒了」、撤销、重抽/补抽新词、修改已确认的 N 或 5:3:2 | 不用 `skipped_at`，不写 `skipped_at` / `daily_draws`；不改 FSRS 算法、参数、阈值或首评次日规则。 |

### 2.2 接口建议（待批准后才写进 02）

`POST /srs/study/quick-known`，用户 access token，沿用 `X-User-TZ` 和学习路由鉴权。请求体：

```json
{
  "word_uid": "w_00000042",
  "operation_id": "4f5d2b8e-06dc-4bc2-a3c0-0a3d7f6e9b11"
}
```

- 没有 `rating`、`hint_level`，也不接受请求方自报 FSRS 值。`word_uid` 和 `operation_id` 的格式校验、错误码、统一信封与现有学习动作一致。
- 成功 `data` 与 `GET /today` 相同（最新 `StudyView`）；不新增 `source`、`quick_known_count` 等字段。该动作成功时，响应中的 `remembered_count` 已 +1，`current_head` 已推进到下一个最小 `queue_rank` 的 waiting 项或为 `null`。
- 前端在 `current_head.stage == "learn"` 时显示「秒了」。点击即发这个请求并直接用返回的 `StudyView` 刷新；用户取消/超时后只能用**同一个** `operation_id` 重试，收到成功响应后不得重新生成 UUID。V1 不新增确认弹窗流程（按钮文案和布局由前端决定）。
- 当 `current_head.stage` 为 `first_recall` 或 `review`，该路由一律 `409/10002`；不提供另一个评分别名。
- 批准后需在 [02 API 契约](../../../docs/02-api-contract.md) 加上本路由、把 `StudyView` 的返回路由列表包含本路由，并在队首状态机增加 `waiting_learn` 的 `quick-known → first_recall/good → done_remembered → +1` 一行。

### 2.3 成功路径的数据与并发语义

在 `plan` 行锁内、同一个事务完成：

1. 校验 `word_uid` / `operation_id`，取今日计划并锁 plan，读 items。**先查已接受的 `study_attempts`**：同一 operation 重放（即使队首已经前进）返回当前最新 `StudyView`，不重复写入；身份或评分不符 → 409/10002。
2. 检查计划属于今天的当地日、未关闭，当前最小 `queue_rank` 的 waiting 项就是该 `word_uid`，其状态是 `waiting_learn`。
3. 用现有路径调 train `compute`，`state_before=null`、`rating=good`、`hint_level=none`。失败/超时/返回空 S/D → `503/90002`，**不写任何东西**；客户端持有同一 operation 重试。
4. compute 成功后，与现行首评 `good` 一样：插入 `user_words` 初始状态（该词还没有 `user_words` 行）、插入 1 条 `review_records`（`state_before=null`、`rating=good`、`hint_level=none`），把该 `study_plan_items` 从 `waiting_learn` 直接置 `done_remembered`（`queue_rank` 不变），插入 1 条 `study_attempts(stage=first_recall, rating=good, review_record_id=…)`。
5. 提交事务并返回最新 `StudyView`。不写 `learn` attempt，不建第二条 review，不改 `study_plans` 的快照或名额，不创建任何新计划项。

`next_review_at` 与现行首评相同，是计划时区的下一当地日 00:00（`scheduled_days` 用现有 `DaysBetween` 口径），**不是** compute 返回的首次间隔；这就是 PRD §7 第 2 条「首评进队：次日起复习」的延续。它不新增调度器，也不绕过 FSRS：下一次看到这个词时仍由 FSRS 复习。

### 2.4 备选与不做

| 方案 | 优点 | 代价／为什么不做 |
|---|---|---|
| 什么都不改，仍走 learn-complete + good | 口径完全一致 | 已会的词仍要学一遍、等队尾、再自评，没有解决需求。 |
| 复用 `skipped_at`，永久不再抽到 | 以后不出现，后端字段现成 | 这不是 v2 已定的 skip 语义（旧 skip 路由已退役）；不写 FSRS、不算 N 会导致名额空耗，若要补抽又改固定计划。用户说「已经会」不等于永远不忘，仍应给 FSRS 下次复习的机会。 |
| 记 `easy`，或按 `first_recall/easy` 给更长初始间隔 | 更贴合「太简单了」的主观感觉 | v2 明确首评只有 again/hard/good；easy 会改已确认的首评次日规则与训练样本口径，需另立决策，不在本稿暗中变更。V1 用 `good`（直接想起）表达已经会。 |
| 秒了后在 `waiting_recall` 上再出现一次，或只做 `learn-complete` | 保留回忆检验 | 没有省掉用户想省掉的步骤，仍是「学了一遍」。 |
| 为「秒了」新加 stage/state 或来源字段 | 可以把秒了次数单独统计 | 需要 DDL + CHECK 迁移、baseline 同步与 stats 新口径；本需求没有要求独立指标。V1 复用现有 `first_recall/good` 足迹，零 migration；要单独统计时另议。 |
| 秒了后补抽新词，或批量秒了 | 保持 N 满额、更快 | 会改当日固定计划和 5:3:2 抽词；批量无法逐词判断是否真的会。V1 逐个、不补抽。 |

### 2.5 不做什么（范围锁）

- 不改 FSRS 公式、参数、阈值、`next_review_at` 次日规则、掌握度展示规则；不调新的算法分支。
- 不改 `learn-complete`、`grade`、`today`、`enter` 的现有行为；不给 `first_recall` 加 `easy`。
- 不恢复、映射或重命名旧 skip 路由；不写 `skipped_at`；不删除旧 skip 数据。
- 不做撤销/回滚已接受动作的接口，不改 N、不改抽词分层、不改统计与 streak；不新增设置项。
- 不实现前端；本稿只给按钮可用的后端动作和验收。

### 2.6 待 owner 拍板

- **Q1（核心）**：是否同意 D1–D8：只对队首 `waiting_learn` 新词，一次点击等同 `learn-complete + first_recall/good`，占今天一个记住名额，写初始 FSRS 并当地次日 00:00 到期？
- **Q2**：首次回忆 `waiting_recall` 阶段是否仍只用原来的「直接想起」，不给该阶段显示「秒了」？
- **Q3**：V1 是否接受无法单独统计「秒了」用了多少次（与普通 `first_recall/good` 共用账本，无新字段）？若必须可观测，需另加来源字段并做数据层审批。
- **Q4**：上面 1.2 的两处旧 skip 描述是否另开文档 PR 清理？本 PR 不越权改。

owner 在 PR 中明确批准以上口径后，才能另开实现 PR；实现 PR 首行必须写「依据：services/srs-service/design/srs-秒了-设计稿.md」。

## 3. 影响面

| 维度 | 影响 |
|---|---|
| 表 / 列 | **不改表、不改列、不加约束**。`study_plan_items.state` 现有 `done_remembered`、`study_attempts.stage` 现有 `first_recall` + `rating=good` 已能合法承载；不新增迁移或 baseline。 |
| 接口 | **新增** `POST /srs/study/quick-known`（不破坏兼容）。其他接口的请求/响应/校验不变；`GET /srs/internal/study-attempts/export` 字段不变。 |
| 服务 | `srs-service` 改路由、service、domain 测试；train 只复用现有 `compute` 调用；`stats-service`、`user-service`、`word-service`、`read-service`、auth **无需改**。 |
| 已存数据 | 无回填、无迁移、无重写。之后成功的秒了会新增普通 `user_words` / `review_records` / `study_attempts` 行；已存的 skip 行和旧动作不改。 |
| 文档 | 批准后实现 PR 需同步 [02 API 契约](../../../docs/02-api-contract.md)、[学习流程 v2](../../../docs/20-学习流程设计稿.md)、[09 前端接入索引](../../../docs/09-前端接口冻结清单.md)、[srs-service README](../README.md)（如涉及）；[03 DB schema](../../../docs/03-db-schema.md) 无表变化可不改；本设计 PR 仅新增本文与 §1.19 看板条目。 |
| 风险 | 误点即完成并占 N 是正常「已会」自评的代价；V1 无撤销。前端只在 `current_head.stage==learn` 显示按钮，成功前禁止重复发新 operation；服务端仍做队首/幂等/计算兜底。 |

## 4. 回滚方式

**无数据层改动，不需要迁移或数据修复 SQL。** 实现 PR 回退（`git revert` 对应提交并部署旧版）即可移除新路由和状态转换。此前已成功的秒了已经是一条合法的 `first_recall/good` 学习记录，保留即可，不 DELETE `study_attempts` / `review_records` / `user_words`。

灰度/回退顺序：先撤前端「秒了」按钮，再回退 srs 路由；这避免旧客户端继续调用已不存在的路由。不要用旧 `operation_id` 重试其他动作；需要回退时也不要用 SQL 手改学习状态。若以后增加字段或状态才另写可执行 SQL 的回滚，不在本设计内。

## 5. 验收标准

以下为**实现 PR**的验收；本设计 PR 只有文档，不能声称任何一条已通过。

| 检查项 | 标准 | 怎么验 |
|---|---|---|
| A1 成功路径 | 队首为 `waiting_learn` 新词时，用该 `word_uid` 调 `POST /srs/study/quick-known` → 200/code 0，返回最新 `StudyView`；`remembered_count` +1，`current_head` 已是下一最小 rank 或 `null`；该项 `done_remembered` | HTTP 契约测试 + 真库集成 |
| A2 FSRS 值 | 只调一次现成 compute（`rating=good`，无旧 state）；新 `user_words` 有非空 S/D 及初始 state；`next_review_at` 等于该时区下一当地日 00:00（忽略首次 interval） | fake compute 固定 now + SQL 读回 |
| A3 账本 | 成功只新增 1 条 `review_records`（`state_before=null`、`rating=good`、`hint_level=none`）、1 条 `study_attempts(stage=first_recall, rating=good, review_record_id 非空)`；没有为该词新增 `learn` attempt | SQL 断言 / 集成用例 |
| A4 名额 | `planned_n`、`initial_review_count`、`initial_new_count` 及计划项数不变；不补抽、不重排现有点的 `queue_rank`；到 N 或无 waiting 时按现行公式 `closed=true` | 边界用例：N−1→N、N 已满、最后一项 |
| A5 compute 不可用 | train 超时/失败/空 S/D → 503/90002；`user_words`、`review_records`、`study_attempts`、计划项和 `remembered_count` 全不变；恢复后用**同一** operation 成功且只落一次 | fake compute 降级 + 重试用例 |
| A6 幂等/冲突 | 同一已接受 operation 重放（含队首已变）返回最新 view、无重复写；同 id 用在其他词/阶段/评分 → 409/10002；同一 `first_recall/good` 的 `/study/grade` 重放按同一动作处理；新 id 对旧队首 → 409 且无写 | 竞态/顺序调用用例 |
| A7 防护 | 非队首、`waiting_learn` 以外的队首、无计划、已 closed、旧当地日 → 409/10002；格式非法 → 400/10001；都无写入 | 表驱动 HTTP 测试 |
| A8 统计与回归 | export 多出恰好这条普通首评记录，`new_learned` 按现行 first_recall 口径计、`reviewed_count` 不计；普通 learn→grade 流程和「首评不能 easy」均不变；既有 srs / stats 测试全绿 | 回归测试 + stats 现有 golden |
| A9 文档与数据层 | 实现 PR 中 [02 契约](../../../docs/02-api-contract.md) 的新路由/状态机与代码一致；旧表结构和 baseline 无 diff；全部改动文档相对链接 0 断链 | `git diff` + 链接检查记录 |
