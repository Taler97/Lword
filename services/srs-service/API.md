# srs-service API（v2 学习流程）

> 给调用方看的服务速查。字段唯一权威是 [docs/02-api-contract.md](../../docs/02-api-contract.md) §4；学习流程依据 [22 · v2 学习流程后端落地设计稿](../../docs/22-v2学习流程-后端落地设计稿.md)，新词快捷永久退出见 [25 · 秒了设计稿](../../docs/25-秒了-设计稿.md)。已切换为固定计划与 `study/*` 路由，并新增 `POST /srs/study/quick-known`，**尚未部署**；旧 `/draw`、`/session/*`、`/skip/{word_id}` 已退役，不做双写。

- 前缀：`/srs`；默认监听 `:8003`（`SRS_LISTEN_ADDR`）。健康检查 `GET /healthz`（存活）与 `GET /readyz`（PostgreSQL 可用，失败 503）在根路径。
- 用户路由：`Authorization: Bearer <auth-service user access token>`；服务端按已验签的数值 `sub` 取 `user_id`。`X-User-TZ` 可带，缺省/非法回退 `SRS_DEFAULT_TZ`（`Asia/Shanghai`）。
- 内部路由：service token + 对应 scope；网关对 `/srs/internal/*` 直接 403。
- 所有响应为 `{code,message,data}` 信封。参数或 JSON 非法 → `400/10001`；需登录但 token 缺失/无效 → `401/20001`，过期 → `401/20002`；无权/缺 scope → `403/30001`；状态或幂等冲突 → `409/10002`；依赖不可用 → `503/90002`；上游 HTTP 失败 → `502`；服务内部错误 → `500/90001`。v2 学习动作不再有 `degraded:true` 成功响应。

## 1. 今日计划

### 1.1 `GET /srs/books`、`GET /srs/books/{book_id}`

用用户 token 查当前可学词书列表/详情；`id` 为 `b_…` 字符串。列表含学习进度，详情含三层剩余分布 `band_remaining`，均按 `user_words` 读时计算。`book_id` 非法 → `400/10001`，不存在 → `404/40001`。

### 1.2 `POST /srs/books/{book_id}/join`

加入并设为当前词书：幂等写入 user-service 的 `current_book_uid`，返回词书详情；不创建计划。已选过也能再次调用，但当天已冻结的计划不受影响。

### 1.3 `GET /srs/today`

用 `X-User-TZ` 的当地日读取计划，**只读**：不建计划、不抽词、不改表。返回 `StudyView`；无计划时 `has_plan:false`、`plan_uid:null`、`current_head:null`，计数为 0。

### 1.4 `POST /srs/study/enter`

进入学习流程，无请求体字段（空 body 或 `{}` 均可）。没有当天计划时，按当前 `current_book_uid` 与 user-service 的 `daily_remember_limit`（N，5–50，默认 20）创建并冻结一份计划：先取已学、未跳过且 `next_review_at < 下一当地日 00:00` 的到期旧词（升序，最多 N 个），余量按 5:3:2 分层确定性补新词（排除已学/已跳过）；候选不足时 `initial_new_count` 仍记名额，但队列可提前耗尽。已有当天计划且同用户同书时直接返回，不再抽词；之后改 N、换书、换时区都不改当天计划。`planned_n` 仅 5–50。

### `StudyView`（today / enter / learn-complete / quick-known / grade 共同响应）

```json
{
  "has_plan": true,
  "plan_uid": "4f5d2b8e-06dc-4bc2-a3c0-0a3d7f6e9b11",
  "local_date": "2026-12-17",
  "timezone": "Asia/Shanghai",
  "planned_n": 20,
  "remembered_count": 3,
  "initial_review_count": 12,
  "initial_new_count": 8,
  "closed": false,
  "current_head": {
    "word_id": "w_00000042",
    "stage": "review",
    "state": "waiting_review",
    "queue_rank": 1
  }
}
```

- `current_head` 是所有 `waiting_*` 项里 `queue_rank` 最小的一项；`stage` 由服务端派生：`waiting_review→review`、`waiting_learn→learn`、`waiting_recall→first_recall`。`today`/`enter` 不 dequeue。`closed:true` 时 `current_head:null`。
- `remembered_count` 只数 `done_remembered` 项；`closed` 为「remembered_count ≥ planned_n」或「没有 waiting 项」。提前结束不补名额。
- 只返回字符串 ID（`plan_uid`、`word_id`），不暴露内部数字 id。

## 2. 学习动作

所有提交成功都返回最新 `StudyView`（`current_head` 已变成下一项或 `null`）。提交请求的单词字段名是 `word_uid`（响应中的 `current_head.word_id` 就是同一个 `w_…` 字符串），必须匹配 `^w_[0-9]{8}$`；`operation_id` 是客户端生成的规范 UUID（8-4-4-4-12 十六进制），一次用户动作一个，超时重试复用。队列按 **当前 `current_head`** 的 `word_id` 和阶段提交，不能跳词。

### 2.1 `POST /srs/study/learn-complete`

请求：`{"word_uid":"w_00000042","operation_id":"4f5d2b8e-06dc-4bc2-a3c0-0a3d7f6e9b11"}`。

- 只接受当前队首且 `waiting_learn` 的新词。不调 train、不写 `user_words`/`review_records`、不加记住数；把该项置 `waiting_recall` 并排到队尾（`queue_rank` 当前最大值 +1），写一条 `stage=learn,rating=null` 的 `study_attempts`。
- 非队首、非 `waiting_learn`、无计划、计划已结束/非当日 → `409/10002`；字段非法 → `400/10001`。

### 2.2 `POST /srs/study/quick-known`

请求：`{"word_uid":"w_00000042","operation_id":"4f5d2b8e-06dc-4bc2-a3c0-0a3d7f6e9b11"}`（没有 `rating`/`hint_level` 字段）。只接受当日当前队首且 `kind=new,state=waiting_learn` 的新词；这是卡片右上角「秒了」的后端接口，`review`/`first_recall` 不能用。

- 成功：该项置 `done_remembered`（`queue_rank` 不变），`remembered_count` +1，正常消耗 `planned_n` 的一个名额；不补名额，不改 `initial_new_count`。
- 永久退出：写 `user_words` 的 `skipped_at=now`（`fsrs_state`、`next_review_at` 为 null），以后不进入复习或新词候选；同时写一条 `stage=quick_known,rating=null,review_record_id=null` 的 `study_attempts`。不调 train/compute、不写 FSRS/`review_records`，没有 `503/90002` 分支。
- 非队首、非 `waiting_learn` 或 `kind != new`、无计划/计划已结束/非当日、该词已有 `user_words`、`operation_id` 冲突 → `409/10002`；字段非法 → `400/10001`。守卫失败不写任何行、不占 `operation_id`。
- 幂等：同一 `operation_id` 的已接受 quick-known 重试（同 plan/word/stage，rating 必须为 null）返回当日最新 `StudyView`，即使队首已移动或计划已结束；同一 op 用于其他动作 → `409/10002`。无 `easy`/批量/撤回/恢复/补名额。

### 2.3 `POST /srs/study/grade`

请求：`{"word_uid":"w_00000042","rating":"good","operation_id":"4f5d2b8e-06dc-4bc2-a3c0-0a3d7f6e9b11","hint_level":"none"}`。

- `rating`：`again|hard|good|easy`；`hint_level` 可省，默认 `none`，可为 `none|l1|l2|l3`。服务端按当前队首状态判断阶段（`waiting_review→review`，`waiting_recall→first_recall`），并计算**有效评分**：`again` 恒 `again`；`l3` 使非 again 变 `again`；`l1/l2` 使 `good|easy` 变 `hard`；其余保持。请求中的原始 `rating` 仍按阶段白名单校验：`first_recall` 不接受 `easy`。落 `study_attempts`/FSRS 的是有效评分。
- `waiting_review` + `again`：不调 compute、不写 `user_words`/`review_records`；仍 `waiting_review`，排到队尾；写 attempt（`stage=review`），不加记住数。
- `waiting_review` + `hard/good/easy`：用旧状态调 train `compute`；成功后更新 `user_words` 并写一条 `review_records`（`state_before` 非空），计划项置 `done_remembered`、记住数 +1，写 attempt。
- `waiting_recall` + `again/hard/good`：以 `state_before=null` 调 train `compute`；成功写初始 `user_words` 与一条 `review_records`，`next_review_at` 固定为计划时区的**下一当地日 00:00**（忽略首次 interval）；`again→done_not_remembered`（不回队尾、不加记住数），`hard/good→done_remembered`（+1），都写 attempt。`scheduled_days` 首评按到下一当地日 00:00 的本地日差记；`fsrs_version` 暂为 null。
- **fail-closed**：首评或需 FSRS 的旧词复习遇到 train 超时、失败或返回空 `new_stability`/`new_difficulty` → `503/90002`；本次不写 `user_words`/`review_records`/attempt，不改状态、记住数或队首。客户端用**同一个 `operation_id`** 重试。SRS 不本地计算、不写空 S/D。
- **幂等**：同一用户内 `operation_id` 唯一。已接受动作再次提交且 plan、word、stage、有效 rating 相同 → 返回当前最新 `StudyView`；相同 `operation_id` 用于不同动作/词/评分 → `409/10002`。失败不占 `operation_id`；并发先锁计划再重查 attempt。
- 错误：未带当天计划、计划已结束、非队首/不是该词、阶段不符、`first_recall` 传 `easy`、旧当地日计划、`operation_id` 冲突 → `409/10002`；参数/格式/UUID/枚举非法 → `400/10001`。

## 3. 状态与连续天数

### `GET /srs/state/{word_id}`

返回单词学习状态；无记录或仅跳过也 200（`mastery:new`，可带 `skipped_at`），已学带 `fsrs_state`、stability/difficulty、`next_review_at` 等。`word_id` 非法 → `400/10001`。

### `GET /srs/streak`

返回当前/最长连续天数与今日是否活跃。按 `study_attempts.created_at` 的用户本地日去重统计：任一**已接受**动作（`learn-complete`、`quick-known`、`review` 的 `again` 与最终通过、首评）都算活跃；无效请求、compute 失败、未进入学习不产 attempt、不算活跃。若今天活跃从今天往前数，否则昨天活跃从昨天往前数，两者皆无为 0。

## 4. 生词本（2026-12-16 已上线）

- `GET /srs/notebook?source=&page=1&page_size=20`：返回调用者 active 项 `{items:[{word_id,source,added_at}],page,page_size,total}`；`source` 可 `srs|reading|manual`；`page` 正整数默认 1，`page_size` 1–100 默认 20，按 `added_at DESC, word_id DESC`；越界页返回空 `items`；不返回 `user_id`/`id`/`removed_at`。
- `POST /srs/notebook/add`：body `{word_id,source}` 都必填；`word_id` 匹配 `^w_[0-9]{8}$`；成功 `{word_id,source,added_at}`。按 `(user_id,word_uid)` 原子 upsert，重加刷新 `source`/`added_at`，软删后重加清 `removed_at`，不产生第二行。
- `DELETE /srs/notebook/{word_id}`：幂等软删 active 行，合法 `word_id` 即使从未收藏也 200，返回 `{word_id,removed:true}`；旧 `40004` 作废。
- 生词本只写 `notebook_entries`，不写 `user_words`/`review_records`/`study_*`，不调 train，不影响计划、记住数、streak、stats。

## 5. 内部接口

### 5.1 状态查询

- `POST /srs/internal/states/batch`，scope `srs:states:read`：body `{user_id:<正整数 number>, word_ids:["w_…",…]}`；1–2000 条，去重保序，只返已有学习状态的词。
- `GET /srs/internal/states/{user_id}`，scope `srs:states:read`：旧分页端点，deprecated；新代码用 batch。

### 5.2 `GET /srs/internal/reviews/export`

scope `srs:reviews:export`；参数 `user_id` 必填，`since` 必填，`until` 可选，ISO 8601 闭区间；`page` 默认 1，`page_size` 默认/上限 1000。响应 `data` 按 `(reviewed_at ASC, id ASC)` 稳定分页，白名单字段：`word_id,rating,hint_level,reviewed_at,interval_before,interval_after,stability_before,stability_after,state_before,state_after,difficulty_before,difficulty_after,elapsed_days,scheduled_days,model_kind,fsrs_version`。只读 `review_records`；v2 后只有真实 FSRS 成功迁移（首评三档 + 最终通过旧词复习）会写入，旧词 `again`/`learn-complete` 不在其中。`fsrs_version` 暂 null。

### 5.3 `GET /srs/internal/study-attempts/export`

scope `srs:attempts:export`；参数 `user_id` 必填，`since` 必填，`until` 可选（ISO 8601 闭区间），`page` 默认 1，`page_size` 默认/上限 1000。响应 `data={attempts,page,page_size,total}`，按 `(created_at ASC, id ASC)`；每条 `{word_id,stage,rating,operation_id,created_at}`，`stage∈learn|review|first_recall|quick_known`，`rating` 为有效评分（`learn` 与 `quick_known` 为 null，首评无 `easy`）。包含 `learn-complete` 与 `review again` 等未写 FSRS 的已接受动作；失败不入账。stats 以此算 `new_learned`（首评去重词含 again）、`reviewed_count`（review attempt 数含 again）、`correct_rate`（review 中非 again 占比、分母 0 为 null）与 `streak_days`（任一已接受 stage，含 `quick_known`）；`quick_known` 不计入 `new_learned`/`reviewed_count`/`correct_rate`/掌握度。

### 5.4 `POST /srs/internal/notebook/add`

scope `srs:notebook:write`（仅 read-service 的 service client）；body `{user_id:<正整数 JSON number>,word_id,source:"reading"}`；`source` 仅允许 `reading`；与公开 add 同一 upsert 语义。用户 token 调 internal、service token 调用户路由、缺 scope → `403/30001`；gateway 对 `/srs/internal/*` 直接 403。

## 6. 与旧契约的差异

- 无服务端 `session_id`/`cursor`/`expires_at`；断点是服务端计划项状态，`current_head` 唯一。
- `GET /today` 只读；旧 `POST /draw`、`GET /session/new`、`GET /session/review`、`POST /session/new/submit`、`POST /session/review/submit`、`POST /skip/{word_id}` 已退役，不保留 501/兼容路由（404）。
- `/internal/states/{user_id}` 不再是旧的「批量按 ID」端点；批量用 `POST /internal/states/batch`。
- v2 首评不再接受 `unknown/vague/known` 或 `easy`；`user_words.initial_self_eval` 停读停写，但历史列与 CHECK 暂留。

## 7. 验证

服务单测见 `services/srs-service/README.md` §验证；真实数据库回放用 `SRS_TEST_DATABASE_URL` 指向测试库，集成用例只清理自己的 fixture。B 机部署与验收证据记在 [docs/05-progress.md](../../docs/05-progress.md)。
