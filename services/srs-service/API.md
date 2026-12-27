# srs-service API（统一学习流程 v3）

> 给调用方看的服务速查。字段唯一权威是 [docs/core/02-api-contract.md](../../docs/core/02-api-contract.md) §4；流程依据 [26 · 统一学习流程设计稿](../../docs/design/26-统一学习流程设计稿.md)；新用户词汇清单与秒杀恢复依据 [30 · 新用户词汇清单测试设计稿](../../docs/design/30-新用户词汇清单测试设计稿.md)（flag `SRS_WORD_CHECKLIST_ENABLED` 默认关闭；设计 PR #111、实现 PR #120 已合并（2026-12-25），尚未部署）。2026-12-19 已上线 v3（PR #92 / 47b0233，见 [docs/core/05 §1.24](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#124-统一学习流程-v3-上线与验收2026-12-19已部署)）：所有词同一条「三选一 → 单词详细页 → 下一个」流程，秒了是跳过旁路并进入秒杀名单（可在名单逐词恢复）；旧 v2 的五态、`learn-complete` / `grade` / 旧 `quick-known` POST 同版退役。

- 前缀：`/srs`；默认监听 `:8003`（`SRS_LISTEN_ADDR`）。健康检查 `GET /healthz`（存活）与 `GET /readyz`（PostgreSQL 可用，失败 503）在根路径。
- 用户路由：`Authorization: Bearer <auth-service user access token>`；服务端按已验签的数值 `sub` 取 `user_id`。`X-User-TZ` 可带，缺省/非法回退 `SRS_DEFAULT_TZ`（`Asia/Shanghai`）。
- 内部路由：service token + 对应 scope；网关对 `/srs/internal/*` 直接 403。
- 所有响应为 `{code,message,data}` 信封。参数或 JSON 非法 → `400/10001`；需登录但 token 缺失/无效 → `401/20001`，过期 → `401/20002`；无权/缺 scope → `403/30001`；状态或幂等冲突 → `409/10002`；依赖不可用 → `503/90002`；服务内部错误 → `500/90001`。v3 学习动作没有 `degraded:true` 成功响应。

## 1. 今日计划

### 1.1 `GET /srs/books`、`GET /srs/books/{book_id}`

用用户 token 查当前可学词书列表/详情；`id` 为 `b_…` 字符串。列表含学习进度，详情含三层剩余分布 `band_remaining`，均按 `user_words` 读时计算。`book_id` 非法 → `400/10001`，不存在 → `404/40001`。

### 1.2 `POST /srs/books/{book_id}/join`

加入并设为当前词书：幂等写入 user-service 的 `current_book_uid`，返回词书详情；不创建计划，也不重置今日计划。已选过也能再次调用，当天计划不受影响。需要换书重开时用 `POST /books/{book_id}/switch`，不要改调 `join`。

### 1.2.1 `POST /srs/books/{book_id}/switch`（2026-12-24 增补）

仅 `SRS_BOOK_SWITCH_RESET_ENABLED=true` 时注册；默认 off 时路由不存在（404），轮次感知读取仍正常。无业务请求体（空 body 或 `{}`），鉴权、词书校验与错误沿用 `join`。成功统一 `200`，`data` 含 `join` 原有词书字段 + `today_plan_action` + `study`（调用后的当前 `StudyView`，与 `GET /today` 同形）。判定顺序基于**计划快照**（`book_uid/round_no`）而非可能已被旧 `join` 改过的设置：

| 有效当天当前计划 | 目标书 | 写入 | `today_plan_action` |
|---|---|---|---|
| 无 | 任意合法书 | 只设当前书，不建计划 | `no_plan` |
| 第 1 轮 | 与计划 `book_uid` 相同 | 只设当前书，不改计划 | `same_book` |
| 第 1 轮 | 与计划 `book_uid` 不同 | 归档第 1 轮并原子建第 2 轮 | `reset_created` |
| 第 2 轮 | 与计划 `book_uid` 相同 | 只设当前书，不改计划 | `same_book` |
| 第 2 轮 | 与计划 `book_uid` 不同 | 只设当前书；今天仍为第 2 轮 | `already_reset` |

“有效当天”要求 `domain.LocalDate(now, 计划.timezone) == 计划.local_date`，`X-User-TZ` 不能复活已跨日的计划。先写并读回 `current_book_uid` 成功后才会尝试重置；只有第 1 轮换到不同书才开启事务，先拿用户级 advisory lock、锁当前计划行，再重查并用当前设置 N（clamp 5–50）建新轮，复制旧轮 `local_date/timezone`，把旧轮 `superseded_at` 设当前时间；同一事务写新计划和 items，提交后返回 `reset_created`。任何失败回滚为旧轮仍当前，设置书可能已改，重试同一目标是安全的；提交后响应丢失则重试得到 `already_reset` 与已提交的 `study`。`no_plan/same_book/already_reset` 不抽词、不写计划、不调 word-service 频段或 train compute；新轮也不调 compute。并发至少保证同一当地日最多两轮、只有一个 `superseded_at IS NULL`，落败者读取胜出当前计划返回，不冒 500。旧轮/items/attempts/FSRS 记录不删，到期结算覆盖用户所有轮次的未结 pending。服务端无法验证用户点过确认，前端在 `round_no=1` 不同书时必须先确认并显示今日进度；`round_no=2` 不同书只能提示“今天已重置过，换书明天生效”，不能承诺再开一轮。

### 1.3 `GET /srs/today`

用 `X-User-TZ` 的当地日读取当前计划，**只读**：不建计划、不抽词、不改表。返回 `StudyView`；无计划时 `has_plan:false`、`plan_uid:null`、`book_uid:null`、`round_no:null`、`current_head:null`，计数为 0，`timing` 仍返回。

### 1.4 `POST /srs/study/enter`

进入学习流程，无请求体字段（空 body 或 `{}` 均可）。先同步补结到期旧 pending（跨该用户全部轮次，失败 `503/90002`，当前计划不动、不建新计划）；成功才按当前 `current_book_uid` 与 `daily_remember_limit`（N，5–50，默认 20）建/恢复当天当前计划：到期候选（已学、未 skipped 且 `next_review_at` 早于下一当地日 00:00）升序最多 N 个；剩余新词名额 `needNew` 先取当前用户有效 active 生词本候选（未学、未 skipped、无 pending，按 `added_at ASC, word_uid ASC`，最多 `min(有效候选数, needNew, floor(N/2))` 个），不足才按当前书 `word_uids` 的三池 5:3:2 分层确定性补未学新词（抽签前剔除已选生词本词），所有词同一流程，不再分 `kind`。改 N、普通换书、换时区都不改当天已建计划；换书重开只走 `/switch`，每当地日最多一次并建 `round_no=2`。候选不足时 `total_items` 可小于 `planned_n`，不补抽。

### `StudyView`（today / enter / switch.study / answer / next 共同响应）

```json
{
  "has_plan": true,
  "plan_uid": "4f5d2b8e-06dc-4bc2-a3c0-0a3d7f6e9b11",
  "local_date": "2026-12-19",
  "timezone": "Asia/Shanghai",
  "book_uid": "b_cet4",
  "round_no": 1,
  "planned_n": 20,
  "total_items": 18,
  "answered_count": 3,
  "closed": false,
  "timing": { "answer_limit_ms": 10000, "known_easy_before_ms": 2000, "known_good_before_ms": 5000 },
  "current_head": { "word_id": "w_00000042", "phase": "answer" }
}
```

- `book_uid` 是当前计划快照的词书，`round_no` 为 `1`/`2`（无计划均 `null`）；前端必须用它标注今日计划来自哪本，不能用设置里的 `current_book_uid` 推断。每个当地日通常一轮，换书重开最多两轮，第 2 轮建出即代表当天重置机会已用；次日正常新建第 1 轮。
- `planned_n` 是建该轮时的 N 快照（5–50），旧轮不因设置变化改写；`total_items` 是实际项数（候选不足时可小于 `planned_n`，不补抽）。剩余新词名额先取有效 active 生词本收藏（按 `added_at ASC, word_uid ASC`，最多 `floor(N/2)`），不足才按当前书 `word_uids` 5:3:2 补未学新词（剔除已选生词本词）。所有项从 `waiting_answer` 开始，固定 `queue_rank` 1..total_items，不回队尾。
- `answered_count` 是已接受 answer 的项数（`showing_detail` 或 `done`），包括停在详情页的当前项和秒了的项；`closed` 当且仅当所有项都 `done`（`current_head:null`）。`current_head` 是未完成项里 `queue_rank` 最小者：`phase=answer` 对应 `waiting_answer`，`phase=detail` 对应 `showing_detail`。v3 不再返回 `remembered_count`、`initial_review_count`、`initial_new_count`、`stage`、`state`、`queue_rank`。
- `timing` 是阈值唯一事实来源（每次响应都带，包括无计划）：`answer_limit_ms=10000`，`known_easy_before_ms=2000`，`known_good_before_ms=5000`。
- 无计划时 `has_plan:false`、`plan_uid:null`、`book_uid:null`、`round_no:null`、`current_head:null`，`planned_n`/`total_items`/`answered_count` 为 0，`closed:false`；`local_date`/`timezone` 仍按请求返回。

## 2. 学习动作

`word_uid` 必须匹配 `^w_[0-9]{8}$`；`operation_id` 是客户端为一次用户动作生成并在重试时复用的规范 UUID（8-4-4-4-12 十六进制）。请求字段严格：收到 `rating`、`hint_level`、日期或任何未知字段 → `400/10001`。`choice` 仅 `instant | unknown | known`；`elapsed_ms` 必须是 JSON 整数 0..10000（字符串、浮点、布尔不接受），**所有 choice 都允许 10000**。成功返回当前最新 `StudyView`。

| 用户选择 | `choice` | `elapsed_ms` | 有效 `rating` |
|---|---|---|---|
| 秒了 | `instant` | 0–10000 | NULL |
| 不认识 | `unknown` | 0–10000 | `again` |
| 认识，2 秒前 | `known` | 0–1999 | `easy` |
| 认识，2–<5 秒 | `known` | 2000–4999 | `good` |
| 认识，5 秒后且未到点 | `known` | 5000–9999 | `hard` |
| 认识，10 秒到点 | `known` | 10000 | `easy` |

- **10 秒到点不自动提交**：前端从 `phase=answer` 可操作起用单调时钟量 `elapsed_ms` 并封顶 10000；到点停表、仍可点三按钮，第一次选择才提交。到点后认识只出 easy、不认识 again，秒了仍走退出。服务端不强制截止；刷新未答卡重新计时。第一次点选后锁按钮，网络重试复用同一载荷与 `operation_id`，失败不占 op。
- **answer 只接受当前队首 `phase=answer`**：成功后同一项置 `showing_detail`（`phase=detail`，仍同队首）。普通选择（`unknown`/`known`）只写一条 pending `study_attempts`（`choice`、`elapsed_ms`、派生 `rating`、`stage`：答前已有 FSRS 状态为 `review`，否则 `first_recall`；`review_record_id=null`），不写 `review_records`、不改 `user_words`、不逐词调 compute。
- **一次批结算**：pending = 本计划 `choice IN (unknown,known) AND review_record_id IS NULL` 的 attempts，按 `created_at,id`。使 `answered_count == total_items` 的最后一条 answer（即使该条是 instant、但之前有 pending）在同一事务调用一次 `POST /train/fsrs/compute-batch`（≤50 条）；成功才每条写一条 `review_records`、回填 `review_record_id`、更新 `user_words` 并返回 200。`reviewed_at` 用 attempt 的 UTC `created_at`（不是结算时刻）；`first_recall` 的 `next_review_at` 固定为 plan 时区 `local_date` 下一 00:00（忽略返回间隔），`review` 按既有 ApplyInterval；首评四档含 easy，`review` 的 again 也进 compute、写记录、不回队尾；新写 `hint_level` 恒 `none`，`state_before=null` 仅首评，`fsrs_version` 暂为 null。
- **部分完成**：未全完成当天不调用；常驻午夜结算器在计划时区 `(local_date + 1)::timestamp AT TIME ZONE timezone <= now()` 且存在 pending 时，对到期的每个 plan 发一次 compute-batch，结清已完成正常子批；启动扫描、周期扫描与 `enter` 到期补结兜底。0 完成、全秒了、无 pending 的 plan 不调用。结算不替用户 next、不把未答 `waiting_answer` 标 done；未答项下一当地日按正常候选重新抽。`enter` 补结失败 → `503/90002`，旧计划不动、不建今日计划，重试 `enter`。
- **失败回滚**：最后一条 answer 触发 compute 超时、非 2xx、缺项、顺序/`item_id` 不符、空 S/D → `503/90002`，**整条 answer 事务回滚**：该项仍 `waiting_answer`、`answered_count` 回退、不新增 pending；此前已提交的 pending 保留。同 `operation_id` 同载荷可重试。非最后 answer 与 instant 自身不调 compute；`next` 永不 503。

### 2.1 `POST /srs/study/answer`

请求：`{"word_uid":"w_00000042","choice":"known","elapsed_ms":1200,"operation_id":"4f5d2b8e-06dc-4bc2-a3c0-0a3d7f6e9b11"}`。只接受当前队首 `phase=answer`；成功 data 为最新 `StudyView`（同词仍为队首，`phase=detail`）。

- **瞬时秒了（instant）**：任何词可答，仍计当天完成一项。同一事务写 `user_words.skipped_at=now` 并把 `fsrs_state/stability/difficulty/next_review_at/last_review_at/last_rating/mastery/initial_self_eval` 置 NULL，`review_count/lapse_count/consecutive_correct_no_hint/total_hints` 置 0（没有 `user_words` 行按该 plan 的 `book_uid` 插入；已有行保留 `book_uid/created_at`），写一条 `study_attempts(stage=quick_known, rating NULL, choice=instant, elapsed_ms, review_record_id NULL)`。不调 compute、不写 `review_records`；计划项 `showing_detail`，之后 `next→done`。历史 `review_records`/`study_attempts` 不删；该词在 skipped 期间不再进任何未来候选；可在秒杀名单逐词恢复（§2.4）。
- **幂等**：`operation_id` 在用户内唯一。同 op 且 `word_uid/choice/elapsed_ms` 全同 → 200 返回**当前最新** `StudyView`（即使已 next、跨日也不改状态）；同 op 异载荷 → `409/10002`。无计划、`closed=true`、旧当地日、当前不是该词、`phase=detail`、数据状态不一致 → `409/10002`。失败不占 op，成功只记一条。

### 2.2 `POST /srs/study/next`

请求 `{"word_uid":"w_00000042"}`，无 `operation_id`。只接受当前 `phase=detail` 队首，置 `done` 并推进到下一项或 `closed:true` / `current_head:null`；**永不调 compute、不写 attempt/review，没有 compute 503**。同一计划该词已经 `done`，重复 `word_uid` → 200 当前最新 `StudyView`，不推进；当前是另一词、非本计划词、旧当地日、`phase=answer`（没答）→ `409/10002`。

### 2.3 `GET /srs/quick-known`（秒杀名单）

查询 `page`（默认 1，正整数）、`page_size`（默认 20，1–100）；只读当前用户 `user_words.skipped_at IS NOT NULL` 的词（含旧 quick-known 历史）。返回 `data={items:[{word_id,skipped_at,word:WordRef|null}],page,page_size,total}`，`WordRef` 为 `{word_id,lemma,phonetic_uk,phonetic_us,pos,gloss_zh}`；按 `skipped_at DESC, word_uid DESC`，页码越界 200 + `items:[]` 且 total 不变。page<1 / page_size 越界 → `400/10001`。word 简版经 word-service 既有 `/words/internal/batch` 批量补，查不到为 `word:null`；word-service 不可达 → `503/90002`。只读名单本身不改任何表；名单包含秒了与学习清单批量跳过的词，逐词恢复见 §2.4。恢复后该词回到未学候选，下次新建计划时按正常规则抽词，不会自动进入当天计划。


### 2.4 `POST /srs/quick-known/{word_id}/restore`

无 body。`word_id` 必须匹配 `^w_[0-9]{8}$`，否则 `400/10001`。只删除当前用户的 `user_words` 中该词 `skipped_at IS NOT NULL` 的行：成功且有删除 → `200 {word_id, restored:true}`；该用户该词没有记录或本就未跳过 → `200 {word_id, restored:false}`（幂等，不写任何表）。只有当前用户的行会被删，不触碰别人；不要求 word-service 可用（word 不存在也按 `user_words` 判断）；不恢复旧 FSRS/计数，不动 `study_attempts` / `review_records` / `study_plans` / `study_plan_items` / 词汇清单快照，也不改写当天计划。已学后被秒了的词恢复后仍是未学候选，下次被抽到时按首评 `first_recall` 处理（旧 attempts 保留）；恢复后可再次秒了。与 `study/enter`、`study/answer`、`study/next`、清单 complete/skip/restore 共用同一 per-user advisory 事务锁（`pg_advisory_xact_lock((0x535253::bigint << 40) | user_id)`）：restore 先提交则新计划可抽到该词；enter 先建立计划则今天不会补抽，明天按候选规则。DB 失败整条回滚 → 500/90001。

### 2.5 新用户词汇清单（flag `SRS_WORD_CHECKLIST_ENABLED`，默认关闭）

完整语义见 [docs/design/30](../../docs/design/30-新用户词汇清单测试设计稿.md)。flag 关闭：`GET /srs/word-checklist` 返回 `state:"unavailable"`（只读、不调 word-service，即使有终态行也读为 unavailable）；`complete`/`skip` 返回 `409/10002`。开启后三条接口都需要 user token，不需要 `operation_id`，不接收 body 里的 `user_id`。

`GET /srs/word-checklist` 只读、不写任何表。`data` 形状：

```json
{"state":"available","checklist_version":"word-checklist-v1","book_id":"b_cet4","items":[{"word_id":"w_00000001","lemma":"abandon"}],"result":null}
```

- `state` 只有 `available | completed | skipped | unavailable`。已有 `vocab_checklist_states` 行 → `completed`（`result={checked_word_ids,checked_count,completed_at}`，`items:[]`，保留提交时的 `checklist_version`/`book_id`，后续换书不变）或 `skipped`（`result:null`、`items:[]`、保留版本/书）。终态读取不调用 word-service。
- 无行且 `user_words`（含仅秒了）、`study_plans`、`study_attempts` 任一有记录，或无合法当前书，或当前书不存在/不支持/无词，或样本为空 → `unavailable`（`book_id` 为当前书或 `null`、`items:[]`、`result:null`）。
- 否则 `available`，`items` 非空且最多 30，`result:null`。样本：user-service 当前书 → word-service 词书词表/`freq_bands`/`batch`；单词必须能查到 lemma 与非空 `freq_band`（`null`/缺省/非法值的词不参与，不归入中频层）。按 band 1/2/3 分池，每池按 `sha256("word-checklist-v1|<user_id>|<book_uid>|<band>|<word_id>")` 升序取前 10，不跨池补位；入选词再按 `sha256("word-checklist-v1|<user_id>|<book_uid>|<word_id>")` 升序展示。仅 available 读取依赖 word-service，不可用 → `503/90002`；book/user 设置依赖错误同样按依赖不可用返回。
- 结果不含音标/词性/释义/例句/频段/分数/对错。

`POST /srs/word-checklist/complete`：body 严格为 `{"checklist_version":"word-checklist-v1","book_id":"b_cet4","checked_word_ids":["w_00000001"]}`，三字段必填、无未知字段；`checklist_version` 为非空字符串（≤32），`book_id` 合法；`checked_word_ids` 必须是字符串数组（可为 `[]`，不能缺失/`null`/含非字符串），元素匹配 `^w_[0-9]{8}$`、不重复、最多 30、且必须全部在重算样本中，否则 `400/10001` 且不写任何表。

- 同一事务内持 per-user advisory 事务锁 → 重算资格/当前书/样本。已有 completed 行且 `checklist_version`、`book_id` 相同且勾选集合完全相同（顺序无关）→ 只读返回原结果与原 `completed_at`，**不重写任何 `user_words`**（之后被 restore 的词不会被重放写回 skipped）。已有行其他情况（换勾选/版本/书，或对 completed 调 skip）或已是 skipped → `409/10002`，不覆盖。无行时版本过期、当前书已变、已有学习数据/计划、书不可用、样本为空 → `409/10002`；勾选词不在重算后的当前样本 → `400/10001`。
- 成功：同一事务写 `completed` 行（版本、`book_uid`、勾选快照、`completed_at=now`）并对每个勾选词按 `study/answer choice=instant` 同一 helper 写 `user_words` skipped 行（`skipped_at=now`、`book_uid`、FSRS/mastery 置空、计数清零，无行则插入）；任一写入失败整条回滚 → 500/90001。不写 plans/attempts/review_records，不调 compute，不自动 join/enter。返回 `200` + completed 视图。

`POST /srs/word-checklist/skip`：body 严格为 `{"checklist_version":"word-checklist-v1","book_id":"b_cet4"}`；校验同 complete。同锁内：已有 skipped 行且版本、书相同 → 200 原样（`skipped_at` 不变）；已有 completed/版本或书不符 → `409/10002`；无行时版本过期、当前书已变、已有学习数据/计划、书不可用 → `409/10002`。成功只写 `skipped` 行，不写 `user_words`、不建计划、不调用 word-service；返回 skipped 视图。

### 2.6 退役与错误

旧 `POST /srs/study/learn-complete`、`POST /srs/study/grade`、`POST /srs/study/quick-known` 同版不再注册（旧 POST 秒了由 answer 的 `choice=instant` 替代，名单是新 GET），不保留别名、不双写。其它错误：缺鉴权 `401/20001`、无权 `403/30001`、通用参数/格式 `400/10001`、依赖不可用 `503/90002`；不泄露内部 URL/凭据。

## 3. 状态与连续天数

### `GET /srs/state/{word_id}`

返回单词学习状态；无记录或仅跳过也 200（`mastery:new`，可带 `skipped_at`），已学带 `fsrs_state`、stability/difficulty、`next_review_at` 等；被秒了后恢复成功的词不再带 `skipped_at`（回到未学视图 `mastery:new`）。`word_id` 非法 → `400/10001`。

### `GET /srs/streak`

返回当前/最长连续天数与今日是否活跃。按 `study_attempts.created_at` 的用户本地日去重：任一已接受 attempt（含 pending 正常 answer、again、instant/quick_known）都算活跃；失败请求、compute 失败、未进入学习不产 attempt。若今天活跃从今天往前数，否则昨天活跃从昨天往前数，皆无为 0。

## 4. 生词本（2026-12-16 已上线）

- `GET /srs/notebook?source=&page=1&page_size=20`：返回调用者 active 项 `{items:[{word_id,source,added_at}],page,page_size,total}`；`source` 可 `srs|reading|manual`；`page` 正整数默认 1，`page_size` 1–100 默认 20，按 `added_at DESC, word_id DESC`；越界页返回空 `items`；不返回 `user_id`/`id`/`removed_at`。
- `POST /srs/notebook/add`：body `{word_id,source}` 都必填；`word_id` 匹配 `^w_[0-9]{8}$`；成功 `{word_id,source,added_at}`。按 `(user_id,word_uid)` 原子 upsert，重加刷新 `source`/`added_at`，软删后重加清 `removed_at`，不产生第二行。
- `DELETE /srs/notebook/{word_id}`：幂等软删 active 行，合法 `word_id` 即使从未收藏也 200，返回 `{word_id,removed:true}`；旧 `40004` 作废。
- 生词本只写 `notebook_entries`，不写 `user_words`/`review_records`/`study_*`，不调 train；写入本身不改今日已生成的计划、计数、streak、stats，但 active 收藏会影响后续新建计划的新词候选顺序（§1.4：到期复习先排，最多 `floor(N/2)` 个，不保证次日）。

## 5. 内部接口

### 5.1 状态查询

- `POST /srs/internal/states/batch`，scope `srs:states:read`：body `{user_id:<正整数 number>, word_ids:["w_…",…]}`；1–2000 条，去重保序，只返当前仍有学习状态的词（无 FSRS 状态的 pending first_recall 或已秒了词缺席是合法的，调用方不得判坏包）。
- `GET /srs/internal/states/{user_id}`，scope `srs:states:read`：旧分页端点，deprecated；新代码用 batch。

### 5.2 `GET /srs/internal/reviews/export`

scope `srs:reviews:export`；参数 `user_id` 必填，`since` 必填，`until` 可选，ISO 8601 闭区间；`page` 默认 1，`page_size` 默认/上限 1000。响应 `data` 按 `(reviewed_at ASC, id ASC)` 稳定分页，白名单字段：`word_id,rating,hint_level,reviewed_at,interval_before,interval_after,stability_before,stability_after,state_before,state_after,difficulty_before,difficulty_after,elapsed_days,scheduled_days,model_kind,fsrs_version`。只读 `review_records`；只在 pending 批 compute-batch 成功时新增，当前包含首评四档（含 easy）与复习四档（含 review again）；`learn`/`quick_known` 不在其中，未结算 pending 也还没有 record。`fsrs_version` 暂 null。

### 5.3 `GET /srs/internal/study-attempts/export`

scope `srs:attempts:export`；参数 `user_id` 必填，`since` 必填，`until` 可选（ISO 8601 闭区间），`page` 默认 1，`page_size` 默认/上限 1000。响应 `data={attempts,page,page_size,total}`，按 `(created_at ASC, id ASC)`；每条 `{word_id,stage,rating,operation_id,created_at}`，`stage∈learn|review|first_recall|quick_known`（`learn` 是旧历史），`rating` 为有效评分（`learn` 与 `quick_known` 为 null；新 `first_recall` 可为 easy）。包含 pending 正常 attempt、review again 等尚未写 record 的已接受动作；`choice`/`elapsed_ms` 不在导出白名单，失败不入账。stats 以此算 `new_learned`（首评去重词含 again/easy）、`reviewed_count`（review attempt 数含 again）、`correct_rate`（review 中非 again 占比、分母 0 为 null）与 `streak_days`（任一已接受 stage 含 quick_known）；`quick_known` 不计 `new_learned`/`reviewed_count`/`correct_rate`/掌握度。

### 5.4 `POST /srs/internal/notebook/add`

scope `srs:notebook:write`（仅 read-service 的 service client）；body `{user_id:<正整数 JSON number>,word_id,source:"reading"}`；`source` 仅允许 `reading`；与公开 add 同一 upsert 语义。用户 token 调 internal、service token 调用户路由、缺 scope → `403/30001`；gateway 对 `/srs/internal/*` 直接 403。

## 6. 与旧契约的差异

- 无服务端 `session_id`/`cursor`/`expires_at`；断点是计划项状态，`current_head` 唯一；`queue_rank` 固定不回队。
- `GET /today` 只读；旧 `POST /draw`、`/session/*`、`/skip/{word_id}` 和 v2 `learn-complete`/`grade`/旧 `quick-known` POST 已退役（404），不保留 501/兼容路由。
- v3 状态只有 `waiting_answer` → `showing_detail` → `done`；无 `kind`，`choice`/`elapsed_ms`/`rating` 是新学习动作的事实来源，10 秒到点不自动提交，到点后 only easy/again。
- `/internal/states/{user_id}` 是旧分页端点；批量用 `POST /internal/states/batch`。`user_words.initial_self_eval` 停读停写，历史列保留。`states/batch` 缺当前状态词合法，不贡献 mastery_distribution。
- 旧 skipped、quick_known 历史保留，继续在候选排除与 `GET /quick-known` 中生效；不复活旧写路径。

## 7. 验证

服务单测见 [services/srs-service/README.md](README.md) §验证；真实数据库回放用 `SRS_TEST_DATABASE_URL` 指向测试库，集成用例只清理自己的 fixture。B 机部署与验收证据记在 [docs/core/05-progress.md](../../docs/core/05-progress.md)。
