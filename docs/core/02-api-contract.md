# 02 · 跨服务接口契约

> 本文档是字段与格式的唯一权威。与 PRD 冲突时，以 PRD 业务语义为准、本文档字段格式为准。

## 0. 全局约定

| 项 | 值 |
|---|---|
| 传输协议 | HTTP/1.1 或 HTTP/2，POST/GET/PUT/DELETE |
| 数据格式 | JSON（`Content-Type: application/json`） |
| 字符编码 | UTF-8 |
| 时间格式 | ISO 8601，UTC，毫秒精度，例 `2026-12-11T03:20:15.123Z` |
| 数值 | JSON number，禁止用字符串传数字 |
| 布尔 | JSON boolean |
| 枚举值 | 固定字符串，大小写敏感 |

### 0.1 鉴权
- 用户接口：请求头 `Authorization: Bearer <access token>`；token 由 `auth-service` 唯一签发，资源服务用 JWKS 公钥本地验签（敏感操作可选 `/auth/introspect`）
- 服务间内部接口：请求头 `Authorization: Bearer <service token>`；service token 由 `auth-service` 用 client 凭证换取，必须带 `token_use=service` 和接口所需 scope
- 用户 token 不能访问内部接口；`X-User-Id`、`X-Service`、`X-Internal-Token` 不再作为凭证（开发态同样不接受）
- `auth-service` 是账号与 token 的唯一权威；`user-service` 不再负责注册登录、口令与 token 签发

### 0.2 统一响应
```json
{ "code": 0, "message": "ok", "data": {} }
```
| HTTP | code | 含义 |
|---|---|---|
| 200 | 0 | 成功 |
| 400 | 1xxxx | 参数错误 |
| 401 | 2xxxx | 未鉴权 / token 无效 |
| 403 | 3xxxx | 无权限 |
| 404 | 4xxxx | 资源不存在 |
| 409 | 5xxxx | 冲突（乐观锁失败 / 重复提交） |
| 429 | 20005 | 限流 / 登录暂时锁定 |
| 500 | 9xxxx | 服务内部错误 |

### 0.3 分页与幂等
- 列表接口统一 `page`（从 1）+ `page_size`，响应含 `total`
- 写操作（评分、保存画布、切换模型）用 `updated_at` 乐观锁，冲突返回 409；**例外**：`PUT /users/me/settings` 是最后写入者胜（last-writer-wins），不做 `updated_at` 条件更新，见 [§2.2](#22-user-service)

## 1. 公共结构体

### WordRef（词简版引用）
```json
{ "word_id": "w_00000042", "lemma": "run", "phonetic_uk": "/rʌn/", "phonetic_us": "/rʌn/", "pos": "v.", "gloss_zh": "跑；运行" }
```

### LearningState（用户对某词的学习状态）
```json
{
  "word_id": "w_00000042",
  "mastery": "learning",          // new | learning | familiar | mastered
  "consecutive_correct_no_hint": 1,
  "total_hints": 0,
  "next_review_at": "2026-12-12T00:00:00.000Z",
  "last_result": "good",           // again | hard | good | easy | null
  "last_reviewed_at": "2026-12-10T03:20:15.000Z"
}
```

### FSRSInterval（train-service.compute 返回）
```json
{ "next_interval_days": 3, "new_stability": 12.5, "new_difficulty": 4.8, "retrievability": 0.86, "model_kind": "universal", "params_version": "v1" }
```

`new_difficulty`、`model_kind`（`universal` / `personalized`）与 `params_version` 都是 srs-service 计算成功后的必读字段；字段缺失或 `model_kind` 非法时按降级处理。

## 2. 身份域：auth-service（前缀 `/auth`）与 user-service（前缀 `/users`）

### 2.1 auth-service

| 方法 | 路径 | 说明 | 鉴权 |
|---|---|---|---|
| POST | `/auth/email/code` | 发送注册邮箱验证码（Resend，6 位码；不泄露邮箱是否已注册） | 无 |
| POST | `/auth/register` | 注册，返回 token 对 + 公开用户信息 | 无 |
| POST | `/auth/login` | 登录，返回 token 对 + 公开用户信息 | 无 |
| POST | `/auth/refresh` | 轮换 refresh token，签发新 access token | refresh token |
| POST | `/auth/logout` | 吊销当前会话链 | refresh token |
| POST | `/auth/logout-all` | 吊销该用户全部会话 | 用户 |
| POST | `/auth/change-password` | 校验旧口令、修改口令、吊销全部会话 | 用户 |
| GET | `/auth/me` | 当前账号公开信息 | 用户 |
| POST | `/auth/service-token` | client 凭证换短时 service token | client 凭证 |
| POST | `/auth/introspect` | 查询 token 状态（P1 可选） | service（`auth:introspect`） |
| GET | `/auth/.well-known/jwks.json` | 验签公钥集 | 无 |
| GET | `/auth/healthz` | 健康检查 | 无 |

> `/auth/.well-known/jwks.json` 返回标准 JWKS 文档本身（`{"keys":[...]}`，不套统一响应信封），便于资源服务直接缓存。

**请求字段**

| 接口 | 字段 |
|---|---|
| email/code | `email`（按 register 同一规则 trim + lower，3–128 且校验格式） |
| register | `email`（3–128，trim+lower）、`email_code`（必填，恰好 6 位 ASCII 数字字符串，保留前导零）、`password`（8–128 字符）、`nickname`（可空，≤64） |
| login | `email`、`password` |
| refresh / logout | `refresh_token` |
| change-password | `old_password`、`new_password` |
| service-token | `client_id`、`client_secret` |
| introspect | `token` |

**Token 响应字段**（register/login 返回 `user`；refresh 只返回 token 对）

```json
{
  "access_token": "...",
  "refresh_token": "...",
  "token_type": "Bearer",
  "expires_in": 900,
  "refresh_expires_in": 2592000,
  "user": { "user_id": "u_000001", "email": "a@example.com", "nickname": "learner", "created_at": "2026-12-15T02:00:00.000Z" }
}
```

- **access token**：EdDSA（Ed25519）JWT，header 带 `kid`；默认 15 分钟。claims：`iss="auth-service"`、`aud="retain-the-word"`、`sub=<数字 user_id 字符串>`、`uid="u_000001"`、`sid=<family_id>`、`token_use="user"`、`iat`、`exp`、`jti`。验签必须校验 `alg/kid/iss/aud/exp/token_use`，缺 `exp` 一律拒绝。
- **refresh token**：opaque 随机串（≥256 bit），服务端只存 SHA-256 哈希；默认 30 天；每次 `/auth/refresh` 轮换，旧 token 复用会吊销整个会话链（family）。
- **service token**：EdDSA JWT，默认 15 分钟；`sub="svc:<client_id>"`、`cid=<client_id>`、`token_use="service"`、`scope` 以空格分隔（如 `users:settings:read word:internal:read`）；响应 `access_token / token_type / expires_in / scope`。
- **邮箱验证码**：`POST /auth/email/code` 只收 `email`。邮箱格式合法时统一返回 `200` 与 `data:{cooldown_seconds:60}`（不区分已注册、冷却中或额度已满；200 仅表示受理）；请求/邮箱格式非法 `400/10001`，Resend 发信失败 `503/90002`，网关 IP 限流 `429/20005`，其他内部错误 `500/90001`；响应 `Cache-Control: no-store`。默认码有效期 600s、成功发信后冷却 60s、单码 5 次错后作废、每邮箱每固定小时最多 5 次发送（含失败尝试）；状态在 `svc_auth.auth_email_codes` 持久化。`email_code` 是 JSON 字符串而非数值（前导零有意义），缺失/类型/长度不合法为 `400/10001`；错/过期/已用/错误次数耗尽统一 `400/20006`「邮箱验证码无效或已过期」。验证码正确但邮箱已注册仍 `409/50001` 并消费该码；注册成功响应仍是 TokenPair，且同事务写 `accounts.email_verified_at = now()`、不回填存量账号。详细规则见 [邮箱验证码注册设计](../../services/auth-service/design/邮箱验证码注册设计.md)。
- **logout/change-password 响应**：`data:null`；改密/全量登出后旧 refresh token 全部失效。
- `GET /auth/me` 返回 `user_id`（`u_...`）、`email`、`nickname`、`created_at`。
- token 相关响应加 `Cache-Control: no-store`；错误码：`10001` 参数、`20001` 未认证、`20002` access 过期、`20003` refresh 无效/过期/已吊销/复用、`20004` 账号禁用（403）、`20005` 限流/锁定（429）、`20006` 邮箱验证码无效或已过期（400）、`30001` 无权限（scope/token_use 不符）、`50001` 邮箱冲突、`90002` 邮箱验证码暂时无法发送（503）。
- 初始 scope：`users:settings:read`、`word:internal:read`、`srs:states:read`、`srs:attempts:export`、`srs:notebook:write`、`srs:reviews:export`、`train:compute`、`train:model:import`、`auth:introspect`。

### 2.2 user-service

| 方法 | 路径 | 说明 | 鉴权 |
|---|---|---|---|
| GET | `/me/settings` | 获取设置 | 用户 |
| PUT | `/me/settings` | 更新设置（每日任务上限 N：计划抽取上限，不是已记住数；辨析自动弹出、提示开关、当前词书、模型档位） | 用户 |
| GET | `/me/fsrs-model-status` | FSRS 模型状态 + 训练进度 | 用户 |
| GET | `/internal/settings/{user_id}` | 内部：取用户设置 | service（`users:settings:read`） |

> 原 `/users/auth/register|login`、`/users/me`、`/users/internal/auth/verify` 退役：账号与登录归 auth-service。user-service 只保留设置/模型状态；用户路由只按已验签 access token 的数值 `sub` 定位 `user_id`（`uid` 只是公开用户号，不用于定位）。设置行首次读写时在同一事务里 `INSERT … ON CONFLICT DO NOTHING` 后读取，按 `user_id` 懒建默认行，不删除或重建已有设置。

**设置响应字段**（GET/PUT `/users/me/settings` 与内部 GET `/users/internal/settings/{user_id}` 同形；不返回内部 `id`/`user_id`）：

| 字段 | 类型 / 默认 | 规则 |
|---|---|---|
| `daily_remember_limit` | 整数，20 | 每日任务上限 N（计划抽取上限，不是已记住数），范围 5–50；`daily_new_words` 已随 v2 删除，不做兼容双字段 |
| `current_book_uid` | 字符串或 `null`，`null` | 当前词书唯一来源；非空字符串最多 32 个字符；`null` 表示清除选择；user-service 不校验词书是否存在（由 srs 校验） |
| `auto_popup_discern` | 布尔，`true` | 辨析自动弹出开关 |
| `hint_enabled` | 布尔，`true` | 提示开关 |
| `fsrs_model_kind` | `"universal"` 或 `"personalized"`，默认 `"universal"` | 模型档位 |
| `updated_at` | UTC ISO 8601 字符串，毫秒精度、`Z` 结尾 | 服务端维护 |

- `PUT /users/me/settings` 收一个 JSON 对象（不是 JSON Patch）；`{}` 合法且仍会懒建设置行后返回。缺省字段保持不变；只有 `current_book_uid` 允许显式 `null` 来清除。其他字段为 `null`、类型不符、越界、未知字段（包括旧字段 `current_book_id`）一律 400、`code=10001`，不做字符串转数值/布尔等隐式转换。该 PUT 是全局 `updated_at` 乐观锁规则的明确例外：最后写入者胜，不要求也不接受 `updated_at` 作为版本号（[§0.3](#03-分页与幂等)）。
- `GET /users/me/fsrs-model-status` 当前是 P2 占位：`{ "model_kind": "universal", "training": { "status": "not_started", "params_version": null } }`。设置没有时区字段，不接受时区参数；学习日界由 srs 的 `X-User-TZ` 处理。
- 内部路由 GET `/users/internal/settings/{user_id}` 只收 service token 且须有 `users:settings:read`；`user_id` 是正整数十进制。常见错误码：参数 10001；未认证 20001；token 过期 20002；无权限 30001；无此接口 40001；内部错误 90001；数据库不可用/未就绪 90002。

## 3. word-service（前缀 `/words`）

| 方法 | 路径 | 说明 | 鉴权 |
|---|---|---|---|
| GET | `/{word_id}` | 单词详情（释义、词形、例句、关系） | 用户 |
| GET | `/search` | 按拼写/前缀/模糊搜索，`?q=&page=&page_size=` | 用户 |
| GET | `/internal/by-lemma/{lemma}` | 内部：词元归一，返词条 ID | 服务间 |
| GET | `/internal/relations/{word_id}` | 内部：取某词所有关系 | 服务间 |
| GET | `/internal/examples/{word_id}` | 内部：取例句 | 服务间 |
| POST | `/internal/batch` | 内部：按一组 ID 批量取简版（WordRef + `freq_band`/`freq_rank`，供 srs 抽词） | 服务间 |
| POST | `/internal/freq-bands` | 内部：按一组 ID 只取 `word_id` + `freq_band`（1–4,096 个，供 srs 学习入口分档） | 服务间 |
| GET | `/internal/normalize` | 内部：词形→词元（`?form=running`） | 服务间 |

`POST /words/internal/freq-bands`（2026-12-20 增补）供 srs 学习入口分档：请求体 `{word_ids:[...]}`，先按首次出现去重，再校验 1–4,096 个且都匹配 `^w_[0-9]{8}$`；请求体/schema 非法或 ID 格式非法 → HTTP 400/code 10001，去重后为空或超过 4,096 个 → HTTP 400/code 10002，缺 token / scope 不足按现有 401/403。成功 `data` 为 `{items:[{word_id,freq_band}],missing:[...]}`：`items` 只含未删除的活动词，每项只有 `word_id` 与 `freq_band`（数据库原值整数或 `null`，`null` 仍在 `items`）；`missing` 只列查询不到的活动词；两个数组都保持去重后的首次出现顺序，合起来覆盖全部请求 ID 且各出现一次。该接口只用于取分档，不是 WordRef 的替代：需要词简版的 quick-known 等调用仍用 `/internal/batch`，旧接口的行为与字段不变。

## 4. srs-service（前缀 `/srs`）

> **2026-12-19 起采用统一学习流程 v3**（[26 · 统一学习流程设计稿](../design/26-统一学习流程设计稿.md)）。所有词走同一条流程，不再分新词与复习阶段；核心是「三选一 + 10 秒倒计时 → 单词详细页 → 下一个」，秒了是跳过旁路并进入秒杀名单，可在名单里逐词恢复（§4「秒杀名单与恢复」）。2026-12-18 的 v2 五态 / learn-complete / grade / quick-known 旧接口已退役，不双写、不灰度。旧 `/draw`、`/session/*`、`/skip/{word_id}` 也已退役；服务端没有 `session_id`、`cursor`、`expires_at`。

### 词书与今日计划

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/books`、`/books/{book_id}` | 词书列表/详情；`id` 为 `b_…`；详情含三层剩余分布 `band_remaining`，进度按已学/总数读时计算 |
| POST | `/books/{book_id}/join` | 加入 / 设为当前书；幂等设当前书，写 user-service 的 `current_book_uid`；不建计划、不重置今日计划 |
| POST | `/books/{book_id}/switch` | 设当前书并按当天计划状态决定是否重开一轮（见下）；成功统一 `200`，含四个 `today_plan_action` |
| GET | `/today` | **只读**当前 `X-User-TZ` 当地日的计划；没有计划返 `has_plan:false`，不创建、不重抽、不改表 |
| POST | `/study/enter` | 建/恢复当天当前计划；先同步补结到期旧 pending（失败 503 且不建新计划），成功才按当前书与 `daily_remember_limit` 建/恢复计划。改 N、普通换书、换时区都不改当天已建计划；换书重开只走 `/switch` |

`POST /books/{book_id}/switch`（2026-12-24 增补，[设计稿](../../services/srs-service/design/srs-book-switch-reset-设计稿.md)）无业务请求体（空 body 或 `{}`），鉴权、词书校验和错误沿用 `join`。它先设 `current_book_uid` 并读回确认，再按计划快照判定；`same_book` 看目标与当前计划的 `book_uid` 是否相同，不看可能已被旧 `join` 改过的设置。动作矩阵：

| 有效当天当前计划 | 目标书 | 结果（写入） | `today_plan_action` |
|---|---|---|---|
| 无 | 任意合法书 | 只设当前书，不建计划；之后 `study/enter` 将建第 1 轮 | `no_plan` |
| 第 1 轮 | 与计划 `book_uid` 相同 | 只设当前书，不改计划、不耗机会 | `same_book` |
| 第 1 轮 | 与计划 `book_uid` 不同 | 归档第 1 轮，原子创建第 2 轮 | `reset_created` |
| 第 2 轮 | 与计划 `book_uid` 相同 | 只设当前书，不改计划 | `same_book` |
| 第 2 轮 | 与计划 `book_uid` 不同 | 只设当前书，今天仍用第 2 轮；次日生效 | `already_reset` |

“有效当天计划”要求当前计划（`superseded_at IS NULL`）的时区下 `local_date` 等于今天；请求的 `X-User-TZ` 只用于定位，不能把已跨日的计划复活来重置。成功 `data` 保持 `join` 的词书字段，另加 `today_plan_action` 与 `study`（调用后的当前 `StudyView`，与 `GET /today` 同形）。`reset_created` 只在本次确实插入第 2 轮时为真；第 2 轮可另选 `planned_n`（当前设置 N 的 clamp 值，5–50），复制旧轮的 `local_date/timezone`，旧轮、items、attempts 和历史 FSRS 全部保留。重置事务失败会回滚到旧轮仍为当前计划；事务提交后响应丢失，安全重试会得到 `already_reset` 与已提交的 `study`，不会再建轮次。`no_plan`、`same_book`、`already_reset` 不访问 word-service 抽词、不写计划、不调用 train compute。

所有返回学习视图的接口（`GET /today`、`POST /study/enter`、`POST /books/{book_id}/switch`、`POST /study/answer`、`POST /study/next`）的 `data` 同为 `StudyView`：

~~~json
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
~~~

- `book_uid` 是当前计划快照的词书 ID，`round_no` 为 `1` 或 `2`。前端必须用它标明“今日计划来自哪本”，不能用 `current_book_uid` 推断（第 2 轮后再换书时两者可以不同）。无计划时 `has_plan:false`、`plan_uid:null`、`book_uid:null`、`round_no:null`、`current_head:null`，`planned_n`/`total_items`/`answered_count` 为 0，`closed:false`，`local_date`/`timezone` 仍按请求的当地日与时区返回；`timing` 每次（含无计划）都返回。
- `planned_n` 是建计划时的 N 快照（5–50）；`total_items` 是实际项数，候选不足时可小于 N，不补抽。到期候选仍是已学、未 skipped 且 `next_review_at &lt; 下一当地日 00:00` 的词，按到期升序取最多 N 个；剩余新词名额先取有效 active 生词本收藏（按 `added_at ASC, word_uid ASC`，最多 `floor(N/2)`，见 §4.2），不足才按当前书 `word_uids` 的 5:3:2 分层确定性补未学新词（剔除已选生词本词）；不再保存 kind 或 initial counts，所有项一开始都是 `waiting_answer`，`queue_rank` 固定 1..total_items，不回队尾。
- 一个当地日最多两轮：第 1 轮由 `study/enter` 正常建立，换书重开仅第 1 轮可经 `/switch` 建第 2 轮；`round_no=2` 已代表重置机会已用，无需另存标记。`study/enter`、`today`、`answer`、`next` 取 `superseded_at IS NULL` 的当前计划；到期结算则覆盖该用户所有轮次（包括被归档的第 1 轮）的未结 pending，成功后只写原计划/attempt 的结算字段，不改当前计划。次日 `study/enter` 正常建新当地日的第 1 轮。发布开关与旧二进制兼容窗口见设计稿 §2.10：`SRS_BOOK_SWITCH_RESET_ENABLED` 默认 off 只关闭路由/第 2 轮写入，不能替代停旧进程或 expand/contract 顺序。
- `answered_count` 是已接受 answer 的项数（`showing_detail` 或 `done`），包括停详情页的当前项和秒了的项；`closed` 当且仅当所有项都 `done`（`current_head:null`）。`current_head` 是未完成项中 `queue_rank` 最小者，`phase` 只有 `answer`（`waiting_answer`）与 `detail`（`showing_detail`）两值；不再返回 `remembered_count`、`initial_review_count`、`initial_new_count`、`stage`、`state`、`queue_rank`。
- `answer` 只接受 `phase=answer` 的当前队首，成功后同一项转 `showing_detail`（仍同队首）；`next` 只接受 `phase=detail` 的队首，把该项置 `done` 并推进到下一项或 `closed:true`。不存在未看详情直接跳下一词。
- `timing` 是阈值唯一事实来源：`answer_limit_ms=10000`；`known` 且 `elapsed_ms &lt; known_easy_before_ms` → easy，`&lt; known_good_before_ms` → good，否则到 `answer_limit_ms` 前 → hard；恰为 10000 的 known 是 easy；`unknown` 恒 again。

### 学习动作

| 方法 | 路径 | 请求 / 行为 |
|---|---|---|
| POST | `/study/answer` | `{word_uid, choice: "instant"|"unknown"|"known", elapsed_ms, operation_id}`；只接受当前队首 `phase=answer`。普通选择写 pending attempt 并转 `showing_detail`，不逐词调 compute；若使 `answered_count == total_items`，同一事务结算本计划全部 pending，可能 `503/90002` 并整条回滚。`instant` 立即跳过并计完成，不写 record、不进 compute 批（词可在秒杀名单恢复）。成功 `data` 为最新 `StudyView`（同词仍为队首，`phase=detail`） |
| POST | `/study/next` | `{word_uid}`，无 `operation_id`；只接受当前 `phase=detail` 队首，置 `done` 并推进；末项 next 后 `closed:true`、`current_head:null`。**永不调 compute、不写 attempt/review**，没有 compute 503 |
| GET | `/quick-known` | 秒杀名单，查询 `page`（默认 1）、`page_size`（默认 20，1–100）；只读当前用户的 `user_words.skipped_at IS NOT NULL` |
| POST | `/quick-known/{word_id}/restore` | 无请求体、无 `operation_id`；只删除当前用户该词 `skipped_at IS NOT NULL` 的 `user_words` 行，`data:{word_id,restored}`。见「秒杀名单与恢复」 |
| GET | `/word-checklist` | 新用户词汇清单状态 / 题单 / 结果；只读，不落库。完整规则见 [30 · 新用户词汇清单设计稿](../design/30-新用户词汇清单测试设计稿.md)，字段见下文「新用户词汇清单」 |
| POST | `/word-checklist/complete` | 提交勾选词；同一事务写清单 completed 快照与跳过 `user_words`；幂等以版本 + 书 + 勾选集合判定 |
| POST | `/word-checklist/skip` | 记一次「先不测试」（`state=skipped`）；不写任何词；同版本同书幂等 |
| GET | `/state/{word_id}` | 无记录/仅跳过也返 200（`mastery:new` 可带 `skipped_at`）；已学带 `fsrs_state` 等状态 |
| GET | `/streak` | 当前/最长连续天数、今日是否活跃；按已接受 `study_attempts.created_at` 的用户本地日去重（含 pending answer 与 instant） |
| GET / POST / DELETE | `/notebook`、`/notebook/add`、`/notebook/{word_id}` | 生词本；2026-12-16 已实现并部署，见 §4.2 与 [生词本设计稿](../historyDesign/services/srs-service/design/srs-notebook-设计稿.md) |

`word_uid` 必须匹配 `w_[0-9]{8}`；`operation_id` 是客户端为一次用户动作生成并在重试时复用的规范 UUID（8-4-4-4-12 十六进制）。`choice` 只收 `instant | unknown | known`；`elapsed_ms` 必须是 JSON 整数 0..10000（不是字符串、浮点或布尔），**所有 choice 都允许 10000**。不收 `rating`/`hint_level`/日期或未知字段；参数非法一律 `400/10001`。有效评分映射：

| 用户选择 | `choice` | `elapsed_ms` | 有效 `rating` | 行为 |
|---|---|---|---|---|
| 秒了 | `instant` | 0–10000 整数 | NULL | 跳过旁路，`stage=quick_known`，不进 compute/record；可在秒杀名单恢复 |
| 不认识 | `unknown` | 0–10000 整数 | `again` | 正常 FSRS 待结 |
| 认识，2 秒前 | `known` | 0–1999 | `easy` | 正常 FSRS 待结 |
| 认识，2–<5 秒 | `known` | 2000–4999 | `good` | 正常 FSRS 待结 |
| 认识，5 秒后且未到点 | `known` | 5000–9999 | `hard` | 正常 FSRS 待结 |
| 认识，10 秒到点 | `known` | 10000 | `easy` | 到点后不记 good/hard |

- **10 秒到点不自动提交**：前端从当前 word 的 `phase=answer` 首次可操作起，用单调时钟量 `elapsed_ms` 并封顶 10000；到点停表、仍可点三按钮，第一次选择才提交。到点后认识只出 easy、不认识 again，秒了仍走退出。服务端不强制截止、不防作弊；刷新未答卡重新计时。第一次点选后锁按钮；网络重试要复用同一载荷与 `operation_id`，失败不占 op。
- **普通 answer 只先写 pending**：同一事务把当前项置 `showing_detail`，写一条 `study_attempts`（`choice`、`elapsed_ms`、派生 `rating`、`stage`：答前有 FSRS 状态为 `review`，无则 `first_recall`；`review_record_id=null`）。不写 `review_records`、不改 `user_words`、不调 train。批成功前不落 FSRS；`next` 只确认详情，不会结算。
- **一次批结算**：pending 也是「本计划全部 `choice IN ('unknown','known') AND review_record_id IS NULL` 的 attempts，按 `created_at,id`」；一个 plan 正常最多一次成功 `POST /train/fsrs/compute-batch`（≤50，一次加载同用户参数）。使 `answered_count == total_items` 的最后一条 answer（包含该条为 instant、但之前仍有 pending 的情形）在同一事务发这一批；若全是 instant/没有 pending 不调空批。成功才为每条 pending 写一条 `review_records`、回填 `review_record_id`、更新 `user_words` 并返回 200。`reviewed_at` 用 attempt 的 `created_at`（UTC），不是结算时刻；`first_recall` 的 `next_review_at` 固定为 plan 时区 `local_date` 的下一 00:00（忽略首评返回间隔），`review` 按既有 ApplyInterval；`first_recall` 允许全部四档（含 easy），`review again` 也进 compute、写记录、不回队尾；新写 `hint_level` 恒 none。`review_records` 的 `state_before=null` 仅首评；`fsrs_version` 暂为 null。
- **部分完成**：未全完成当天不调用；srs 常驻午夜结算器在计划时区 `(local_date + 1)::timestamp AT TIME ZONE timezone &lt;= now()` 且存在 pending 时，对到期每个 plan 发一次 compute-batch，结清已完成正常子批；启动扫描、周期扫描与 `enter` 到期补结兜底（仍不依赖用户 enter）。0 完成、全秒了、无 pending 的 plan 不调用。结算不替用户 next、不把未答 `waiting_answer` 标 done、不强行关闭旧计划；未答项下一当地日按正常候选重新抽。若 enter 时补结失败→`503/90002`，旧计划不动、不建今日计划，重试 enter 即可。
- **instant（秒了）skip**：任何词都可选；同一事务写 `user_words.skipped_at=now` 并把 `fsrs_state/stability/difficulty/next_review_at/last_review_at/last_rating/mastery/initial_self_eval` 置 NULL，`review_count/lapse_count/consecutive_correct_no_hint/total_hints` 置 0（没有 user_words 行则按该 plan 的 `book_uid` 插入；已有行保留 `book_uid/created_at`），写一条 `study_attempts(stage=quick_known, rating=NULL, choice=instant, elapsed_ms, review_record_id=NULL)`。不调 compute、不写 `review_records`，仍 `answered_count+1`、计划项 `showing_detail`、之后 `next→done`。历史 `review_records/study_attempts` 不删；该词在 skipped 期间不进未来候选；可在秒杀名单逐词恢复（见下）。
- **秒杀名单与恢复**：`GET /srs/quick-known` 的 `data` 为 `{items:[{word_id,skipped_at,word:{word_id,lemma,phonetic_uk,phonetic_us,pos,gloss_zh}|null}],page,page_size,total}`，包含当前用户所有 `skipped_at IS NOT NULL` 的词（含旧 quick-known 历史与词汇清单批量跳过的词），按 `skipped_at DESC, word_uid DESC`，页码越界 200 + `items:[]` 且 total 不变。page &lt;1 / page_size 越界 → `400/10001`。word 简版用 word-service 既有 `/words/internal/batch` 补，查不到则 `word:null`；word-service 不可达→`503/90002`。列表响应形状与分页语义不变，没有删除/移出接口，不借 `/notebook`。
  - **逐词恢复**：`POST /srs/quick-known/{word_id}/restore`，无请求体、无 `operation_id`，word-service 不可用也可用。`word_id` 必须匹配 `w_[0-9]{8}`，否则 `400/10001`；用户只从 token 取。同一事务按 `(user_id, word_uid)` 锁定并**仅当当前用户该行 `skipped_at IS NOT NULL` 时 DELETE**，成功后 `200`，`data` 为 `{"word_id":"w_00000001","restored":true}`；重复点、该词当前没跳过或合法但从未存在的 `word_id` → `200` + `restored:false`，不写任何东西、不 404；不能删别的用户的行。只删这一条 skipped `user_words` 行，不恢复旧 FSRS / mastery / 计数（这些在跳过时已清空），不写或改 `study_plans` / `study_plan_items` / `study_attempts` / `review_records`；不改 `vocab_checklist_states` 的 completed 快照。恢复后该词回到未学候选（`GET /state/{word_id}` 为 `mastery:"new"`、`skipped_at:null`），下一次**新建**计划按当时当前书、5:3:2、每日 N 与未结清 attempt 排除等正常规则决定是否抽到；已有今日计划不变、不插不重算、不自动 `study/enter`。若该词曾学过再被跳过，恢复后首次结算仍是 `first_recall`；之后可再次被秒了并以新的 `skipped_at` 回到名单。
  - 与 `study/enter`、`study/answer`、`study/next`、清单 `complete` / `skip`、`restore` 共用同一 per-user 事务锁（`pg_advisory_xact_lock`）；恢复先提交则随后新建的当日计划可正常抽到它，`enter` 先提交则已建当日计划不变。失败整条回滚。
- **answer 幂等与错误**：`operation_id` 在用户内唯一。同 op 且 `word_uid/choice/elapsed_ms` 全同→200 返回**当前最新** `StudyView`（即使已 next、跨日也不改状态）；同 op 异载荷→`409/10002`。无计划、`closed=true`、旧当地日、当前不是该词、`phase=detail`、数据状态不一致→`409/10002`。最后一条触发批 compute 失败（超时、非 2xx、缺项、顺序或 `item_id` 不符、空 S/D）→`503/90002`，**整条 answer 的事务回滚**（该项仍 `waiting_answer`、`answered_count` 回退，不新增 pending；此前已提交的 pending 保留），同 op 同载荷可重试。非最后 answer 与 instant 自身不调 compute；`next` 永不 503。
- **next 幂等**：同一计划该词已经 `done`，重复 `word_uid` →200 当前最新 `StudyView`，不推进；当前是另一词、非本计划词、旧当地日、`phase=answer`（没答）→`409/10002`。next 不写 attempt，不需要 `operation_id`。
- 旧 `POST /srs/study/learn-complete`、`POST /srs/study/grade`、`POST /srs/study/quick-known` **同版不再注册**（旧 POST 秒了由 answer 的 `choice=instant` 替代，名单是新 GET），不保留别名、不双写。其它错误：缺鉴权 `401/20001`、无权 `403/30001`、通用参数/格式 `400/10001`、依赖不可用 `503/90002`；错误信封同 §0.2，不泄露内部 URL/凭据。

### 新用户词汇清单（feature flag `SRS_WORD_CHECKLIST_ENABLED`，默认关闭）

完整产品语义、题面文案、可访问性与恢复交互见 [docs/design/30 · 新用户词汇清单测试设计稿](../design/30-新用户词汇清单测试设计稿.md)。服务端 flag 关闭时 `GET` 返回 `state:"unavailable"`，`complete` / `skip` 返回 `409/10002`。三条接口都要用户登录，用户从 token 取，不接收 `user_id`，不需要 `operation_id`。

`GET /srs/word-checklist` 只读，不落库；flag 关闭始终 `unavailable`（即使有终态行；重启前已存在的终态行在 flag 关闭时也读为 `unavailable`）。`data` 形状：

```json
{"state":"available","checklist_version":"word-checklist-v1","book_id":"b_cet4","items":[{"word_id":"w_00000001","lemma":"abandon"}],"result":null}
```

- `state` 只有 `available | completed | skipped | unavailable`。`book_id` 为当前书，无当前书时 `null`；`available` 时 `items` 非空（最多 30，按展示顺序）且按当前书 / 当前用户重算；其他状态 `items:[]`，保留提交时的 `checklist_version` 与 `book_id`。`result` 只有 `completed` 非空：`{"checked_word_ids":[...],"checked_count":<len>,"completed_at":"<UTC ISO-8601>"}`（`checked_word_ids` 为完成时快照，恢复不修改）；`available` / `skipped` / `unavailable` 为 `null`。
- **取样**：仅 `available` 时读当前用户设置与 `books`，调用 word-service 内部 `/words/internal/freq-bands` 与 `/words/internal/batch`。按当前书去重后，仅保留 word-service 能查到 lemma 与非空 `freq_band` 的词（`null`/缺省/非法 band 或 lemma 为空的词不参与，不归入任何层），再按词频层（band 1 / 2 / 3）分入高频 / 中频 / 低频三层；每层按 `sha256("word-checklist-v1|<user_id>|<book_uid>|<band>|<word_id>")` 升序取最多 10 个（不跨层补位，每层不足 10 就取实际数量）；入选词再按 `sha256("word-checklist-v1|<user_id>|<book_uid>|<word_id>")` 升序作为展示顺序；空则 `unavailable`。`checklist_version` 当前固定 `word-checklist-v1`。word-service 依赖不可用 → `503/90002`，但若该用户已有终态快照或 flag 关闭，则直接读状态、不依赖 word-service。
- **`available` 资格**：flag 开、无终态行、有合法当前书、当前书存在且 `kind=static` 且有词、用户没有任何 `user_words` 行、没有 `study_plans` 行、没有 `study_attempts` 行，且样本非空。否则 `unavailable`（无当前书 `book_id:null`）。老用户（含只有 skipped 行、只有旧计划或旧 attempt）不邀请。

`POST /srs/word-checklist/complete` 请求体 `{"checklist_version":"word-checklist-v1","book_id":"b_cet4","checked_word_ids":["w_00000001"]}`，三字段必填（`checked_word_ids` 可为空数组 `[]`，不可为 `null` 或省略），未知字段 / 类型非法 → `400/10001`。`checked_word_ids` 最多 30、不重复、全部匹配 `w_[0-9]{8}` 且必须都在服务端重算的当前样本内，否则 `400/10001`，且不写任何东西。

- 新提交（无终态行）：必须在同一事务内先持 per-user 锁，再按 §2.5 重算资格与样本；已无资格、`book_id` 已不是当前书、`checklist_version` 不是当前版本 → `409/10002`；若样本已变化导致勾选词不在重算后的当前样本 → `400/10001`。两种失败都不写任何东西、不改计划。
- 成功：同一事务写 `vocab_checklist_states`（`state=completed`、原样版本 / 书、`checked_word_ids` 快照、`completed_at=now`）并对每个勾选词按既有 instant 跳过写形态写 `user_words`（`skipped_at=now`、`book_uid` 为该当前书、FSRS / mastery / 计数清空或清零，不存在则插入；与 `study/answer choice=instant` 共用同一 helper）。任一写入失败整条回滚（状态与 `user_words` 都不落）。返回 `200` + completed 形态。
- 已是 `completed`：同 `checklist_version` + 同 `book_id` + 同一勾选集合（顺序无关）重试 → `200` 返回原结果与原 `completed_at`，**只读，不重写任何 `user_words`**（已恢复的词不会被重放写回 skipped）；换任何勾选、版本或书 → `409/10002`，不覆盖旧结果。已是 `skipped` → `409/10002`（任何 complete）。终态幂等比较不要求已换成当前书。
- 写完后该用户立即是「老用户」：`GET` 返回 completed 快照（不依赖 word-service），之后换书不改快照。

`POST /srs/word-checklist/skip` 请求体 `{"checklist_version":"word-checklist-v1","book_id":"b_cet4"}`（未知字段 / 缺失或非法 → `400/10001`）。当前 `available` → `200` 返回 skipped 形态（`state=skipped`、`result:null`、`items:[]`）；同版本同书已是 `skipped` 再调 → `200` 原样（幂等，不改时间）；`completed`、版本或书不符、已无资格 → `409/10002`，不抹结果。skip 只写状态行，不写 `user_words`、不建计划，不依赖 word-service；flag 关闭 → `409/10002`。

错误码：缺鉴权 `401/20001`，参数 / 格式非法 `400/10001`，状态或版本冲突 `409/10002`，依赖不可用 `503/90002`；错误信封同 §0.2，`data:null`，不回显内部 URL 或凭据。`complete` / `skip` 与 `study/enter` 共用 per-user 锁；与 `enter` 的竞争只允许一方先完成，另一方按上述 409 / 计划语义返回（不会既建计划又写跳过词）。

### 内部接口

| 方法 | 路径 | 鉴权 / 说明 |
|---|---|---|
| POST | `/internal/states/batch` | 服务 token `srs:states:read`；请求 `{user_id, word_ids[]}`，1–2000 条去重保序，只返存在学习状态的词 |
| GET | `/internal/states/{user_id}` | 服务 token `srs:states:read`；旧分页端点，deprecated；请勿再用来无界拉全量 |
| GET | `/internal/reviews/export` | 服务 token `srs:reviews:export`；训练导出，见 4.1；只含实际写 FSRS 的成功迁移，不是所有已接受动作的全集 |
| GET | `/internal/study-attempts/export` | 服务 token `srs:attempts:export`；stats 统计用已接受动作账本，见 4.3 |
| POST | `/internal/notebook/add` | 服务 token `srs:notebook:write`；已实现并部署，read 现在走该路径。见 §4.2 / [生词本设计稿](../historyDesign/services/srs-service/design/srs-notebook-设计稿.md) |

- 用户路由只收 auth-service 用户 access token（按已验签的数值 `sub` 定位 `user_id`，`uid` 只是公开用户号）；内部路由只收带 scope 的 service token；不信任旧身份头。`X-User-TZ` 可带，缺省/非法回退服务默认时区。旧 `daily_draws` 不再读写，`daily_draws` 表暂留；`user_words.initial_self_eval` 停读停写。
- 对外 ID 一律字符串（`w_…` / `b_…` / `u_…`）；只有内部协议约定的 `user_id` 可数字。错误用统一信封；本流程的状态/队首/幂等冲突 409，参数 400，缺鉴权 401，无权 403，依赖不可用 503，上游 502 且不泄露内部 URL/凭据。
- 2026-12-19 统一流程有数据层 migration（见 [03](03-db-schema.md) §3.5）：旧 plan item 五态迁为三态、删 kind/两个 initial count，`study_attempts` 新增 `choice`/`elapsed_ms` 与映射 CHECK/待结索引；`user_words`/`review_records` 结构不改。旧 skipped、quick_known 历史保留并在名单/候选中生效。

#### 4.1 `GET /srs/internal/reviews/export` 参数与字段

训练数据入口，见 [07-fsrs-architecture.md](07-fsrs-architecture.md) §5。

| 参数 | 说明 |
|---|---|
| `user_id` | 必填。一次导出一个用户 |
| `since` / `until` | 必填 `since`；ISO 8601，闭区间；until 可缺省 |
| `page` / `page_size` | 默认 `1` / `1000`，上限 1000，沿用全局分页约定 |

**导出字段白名单**（不含任何用户画像字段）：

~~~json
{
  "word_id": "w_00000042",
  "rating": "good",
  "hint_level": "none",
  "reviewed_at": "2026-12-15T12:00:00.000Z",
  "interval_before": 6,
  "interval_after": 16,
  "stability_before": 6.2,
  "stability_after": 16.19,
  "state_before": "review",
  "state_after": "review",
  "difficulty_before": 5.1,
  "difficulty_after": 4.9,
  "elapsed_days": 6,
  "scheduled_days": 16,
  "model_kind": "universal",
  "fsrs_version": null
}
~~~

`interval_after` 来自 `scheduled_days`；首评的 `state_before` 为 null。导出只读 `review_records`，不跨库；`review_records` 只在 pending 批结算成功时新增。当前新记录包含首评四档（含 easy）与复习四档（含 review again）；`learn`/`quick_known` 不在此导出，未结算 pending 也还没有 record。旧版本可能写入的降级行没有 `degraded` 列可识别，不要用 interval 是否相等猜测；v2 之后新写入的都是 compute 成功样本。

#### 4.2 生词本（已实现并部署）

> 2026-12-16 owner 批准 [srs 生词本设计稿](../historyDesign/services/srs-service/design/srs-notebook-设计稿.md)（D1–D9），4 条生词本路由已实现、部署并通过 69 项真实验收（[docs/core/05 §1.13](https://github.com/Taler97/retain-the-word/blob/cf8224d0c2447faf5354a6f0fc1cde70eb62062a/docs/05-progress.md#113-srs-service-生词本实现上线与真实数据验收2026-12-16)）；此前 501 状态已解除。表结构见设计稿 §2.2 与 [03](03-db-schema.md) §3.7。2026-12-24 owner 又批准 [生词本接入学习闭环设计稿](../design/31-生词本接入学习闭环设计稿.md)，并新增自动候选语义（无 DDL、无路由/响应字段变化）：加入生词本本身**不创建**学习记录、不写 FSRS 字段，但 active 收藏会自动成为后续新建每日计划的新词优先候选（单次最多 N/2，今天已生成的计划不改，不保证次日）。

用户路由（auth-service 用户 access token，`token_use=user`；`user_id` 只取已验签的数值 `sub`，body 自报 `user_id` 无效）：

- `GET /srs/notebook?source=&page=1&page_size=20`：只返回调用者的 active 行。`source` 可选 `srs`/`reading`/`manual`；`page` 正整数默认 1，`page_size` 1–100 默认 20；`total` 是应用同 source 过滤后的 active 总数。响应 `{items:[{word_id,source,added_at}],page,page_size,total}`；顺序 `added_at DESC, word_uid DESC`；页越界仍 200、`items:[]`、`total` 不变。非整数/越界/source 非法 → 400/10001。不返回 `user_id`/`id`/`removed_at`。
- `POST /srs/notebook/add`：body `{word_id,source}` 两字段都必填；`word_id` 匹配 `^w_[0-9]{8}$`（不接受裸数字），`source` 三选一；缺失/非法 → 400/10001。成功 data 为 `{word_id,source,added_at}`。按 `(user_id, word_uid)` 单条原子 upsert：持续 active 的重加也刷新 `source` 与 `added_at`；软删后再加会清 `removed_at`，不产生第二行。客户端不能传 `added_at`。
- `DELETE /srs/notebook/{word_id}`：软删当前 active 行（不物理删除）。已软删或从未收藏的合法 word_id 同样 HTTP 200、code 0、`data:{word_id,removed:true}`；不刷新旧 `removed_at`。**旧 v1 的 40004 作废**，不再定义。再次 add 可恢复。

内部路由（只有 auth-service service token + scope `srs:notebook:write`，仅给 read-service 的 service client）：

- `POST /srs/internal/notebook/add`：body `{user_id:&lt;正整数 JSON number&gt;,word_id,source:"reading"}`；`source` 只允许 `reading`，其他 → 400/10001；word_id 同上。成功 data 与公开 add 相同，语义为同一 upsert。用户 token 调 internal、service token 调用户路由、缺 scope/service → 403/30001；无 token/无效 → 401/20001；过期 → 401/20002；DB 失败 → 500/90001（不泄 SQL/DSN）。gateway 继续对 internal 路径 403。

生词本写入只写 `svc_srs.notebook_entries`，**不创建** `user_words`/`review_records`/`daily_draws`，不写 FSRS 字段，不调 train，不直接改变连续天数和统计；但会影响后续新建学习计划的新词候选顺序：`POST /srs/study/enter` 真正新建今日计划时，先排到期复习，剩余新词名额 `needNew` 优先取当前用户 active 收藏中未学、未 skipped、无 pending 的词，按 `added_at ASC, word_uid ASC` 最多取 `min(有效候选数, needNew, floor(N/2))` 个；不足的名额才按当前书 `word_uids` 的三池 5:3:2 抽（抽签前剔除已选生词本词）。计划总额不超过原 `planned_n`，新词部分不超过 `needNew`；候选不足时仍按既有契约 `total_items < planned_n`，不补抽。已生成的今日计划不改，不保证次日；未抽中或已排入都不消耗收藏，学成/秒了后自动退出新词候选但收藏仍保留，移出生词本只影响之后的计划。P0 不查 word-service、不设跨库 FK（只校验 word_id 格式，也就不会因 word-service 故障而 502）且不为生词本候选额外调 word-service/train。目标 read 实现在 `ServiceTokenProvider.getToken()` 后走 internal 路由，不再透传用户 Authorization；`POST /read/articles/{article_uid}/notebook` 的 `{added,failed,total,succeeded}` 响应保持（部分失败仍 HTTP 200，失败项 `failed[]` 保留）。所有 `added_at/removed_at` 为 UTC 语义的 timestamp without time zone（写入 `now() AT TIME ZONE 'UTC'`，API 为 UTC RFC3339 毫秒）。完整边界、发布顺序、回滚与验收见设计稿 §2–§5。

#### 4.3 `GET /srs/internal/study-attempts/export` 参数与字段

stats-service 的日指标与 streak 数据源；只读 `study_attempts`，不跨库。要求 service token + scope `srs:attempts:export`（缺 scope 403/30001，缺 token 401/20001）。

| 参数 | 说明 |
|---|---|
| `user_id` | 必填，正整数，一次导出一个用户 |
| `since` / `until` | `since` 必填；ISO 8601，闭区间，`until` 可缺省 |
| `page` / `page_size` | 默认 `1` / `1000`，`page_size` 上限 1000（超过按上限截），沿用全局分页约定 |

响应 `data` 为 `{attempts:[...],page,page_size,total}`；`attempts` 按 `created_at ASC, id ASC` 排序。`total` 是同一 `user_id` 与时间窗的已接受动作总数。每条白名单字段：

~~~json
{
  "word_id": "w_00000042",
  "stage": "review",
  "rating": "again",
  "operation_id": "4f5d2b8e-06dc-4bc2-a3c0-0a3d7f6e9b11",
  "created_at": "2026-12-17T12:00:00.000Z"
}
~~~

- `stage` ∈ `learn|review|first_recall|quick_known`（`learn` 是旧历史）；`rating` 为有效评分 `again|hard|good|easy`，`learn`/`quick_known` 为 null。统一流程新写 `first_recall` 也可为 easy；正常 `review again` 现在进 compute 并写 record，但仍在 attempts；被接受的 pending normal attempt（未结算）也已在账本。验证失败/依赖失败从不入账；`choice`/`elapsed_ms` 不在导出白名单，不改变导出 shape。
- 统计口径：`new_learned` = 当日本地日 `stage=first_recall` 的不同 `word_id`（四档含 again/easy）；`reviewed_count` = 当日 `stage=review` 的 attempt 条数（含 again）；`correct_rate` = 同分母中 `rating != "again"` 的比例（无分母为 null）；`streak_days` = 任一已接受 attempt（含 pending answer、again、quick_known）的当地日连续天数；`mastered_count`/分布仍取 `states/batch` 当前已学词。`quick_known` 只算活跃日，不进 `new_learned`/`reviewed_count`/`correct_rate`/掌握度，也没有单独的公开指标。与 §7.2/§7.3 一致；stats 的 `first_recall` rating 白名单必须接受 easy。

## 5. train-service（前缀 `/train`）

| 方法 | 路径 | 说明 | 鉴权 | 阶段 |
|---|---|---|---|---|
| GET | `/fsrs/params` | 取当前通用冷参数 | 服务间 | P0 |
| POST | `/fsrs/compute` | 单条算下次间隔（旧接口，保留兼容，新 srs 不调用） | 服务间 | P0 |
| POST | `/fsrs/compute-batch` | 一个计划的一批待结 attempt，**一次加载参数、逐条算**；新 srs 唯一调用入口 | 服务间 | P0 |
| POST | `/fsrs/curve` | 12 档到期曲线（入参同 `compute`，响应 `by_rating`） | 服务间 | P1 |
| GET | `/params/{user_id}` | 取用户个性化参数（无则通用 `v1`） | 服务间 | P2 |
| PUT | `/params/{user_id}` | 保存用户个性化参数（`weights` 必须 21 个，版本 +1） | 服务间 | P2 |
| DELETE | `/params/{user_id}` | 删除个性化参数，回退通用 | 服务间 | P2 |
| GET | `/fsrs/readiness/{user_id}` | 数据准备度 0–100% + 预计天数 | 服务间 | P1 |
| POST | `/fsrs/train` | 触发训练，立即返回 `202 + task_id`（异步） | 服务间 | P2 |
| GET | `/fsrs/train/status/{user_id}` | 训练进度 / 结果 | 服务间 | P2 |
| POST | `/fsrs/model/switch` | 启用 / 回退模型 | 服务间 | P2 |
| POST | `/internal/models/import` | 内部：接收离线 trainer 产出的 `model.json`（只存候选，不启用） | trainer | P2 |

`srs-service` 在**一个当日计划的一批已接受正常答案待结时**只调一次 `POST /train/fsrs/compute-batch`（最多 50 条，整批原子）；它不再逐词调 `compute`，新 srs 也一次都不调用旧单条接口（单条只为旧调用方保留兼容）。冷启动期用 `svc_train.fsrs_params_universal` 里的通用参数（**参数是数据，不是代码常量**）。

> 2026-12-19 实际实现：原来 2026-12-16 的 `/train/fsrs/compute`、`/train/fsrs/curve`、`/train/fsrs/params`、`/train/params/{user_id}`（GET/PUT/DELETE）、`/train/fsrs/model/switch`、`/train/internal/models/import`、根 `/healthz` 与 `/` 之外，新增 `/train/fsrs/compute-batch`；表中其余 P1/P2 仍是设计，无路由。除根 `/healthz`、`/`、docs 外全部要 auth-service 的 EdDSA service token：compute/compute-batch/curve/GET 参数要 `train:compute`，import/switch/写参数要 `train:model:import`。过期 401/20002、无效 401/20001、scope 或 token_use/role 不符 403/30001。B 机生产 `TRAIN_PARAM_WRITE_ENABLED=false`（写路由 403/40005）。

### 5.1 `POST /train/fsrs/compute` 字段定义

算法与黄金用例见 [06-fsrs.md](06-fsrs.md)。旧单条接口请求（保留兼容）：

~~~json
{
  "user_id": "u_000001",
  "word_id": "w_00000042",
  "rating": "good",
  "hint_level": "none",
  "stability": 2.3065,
  "difficulty": 2.1178,
  "elapsed_days": 1,
  "reviewed_at": "2026-12-11T03:20:15.123Z"
}
~~~

| 字段 | 类型 | 说明 |
|---|---|---|
| `user_id` | number \| string | srs-service 传自己的数值型用户 ID；train-service 兼容字符串 ID |
| `word_id` | string | `w_` 开头的词 UID |
| `rating` | string | `again / hard / good / easy`；调用方已按规则映射后的有效评分；旧接口兼容 1..4 数字 |
| `hint_level` | string | `none / l1 / l2 / l3`，仅留痕；**统一流程新写恒为 `none`**（v2 的旧 hint 已退役） |
| `stability` | number \| null | `null` = 首评，按初始公式算 |
| `difficulty` | number \| null | 同上；`stability` 非空则必须同时给 `elapsed_days` |
| `elapsed_days` | number | 距上次复习天数，`&lt; 0` 按 `0` 处理 |
| `reviewed_at` | string | UTC RFC3339；**srs 传该 attempt 的 `created_at`（用户答选时刻），不是结算时刻** |

响应 `data`（即 §1 的 `FSRSInterval`）：

~~~json
{ "next_interval_days": 7, "new_stability": 7.3155, "new_difficulty": 2.1109, "retrievability": 0.9468, "model_kind": "universal", "params_version": "v1" }
~~~

`retrievability` 在**首次学习**（`stability` 传 `null`）时为 `null`：此时还没有“上次复习”，保留率无意义，不伪造成 `1.0`。

### 5.1.1 `POST /train/fsrs/compute-batch`（统一学习流程）

srs 在每个**当日计划**的正常答案待结时以一批调用一次；不逐词调用，也不发 `choice=instant` 的秒了 attempt（`stage=quick_known` 无评分，永不进 compute）。同 scope `train:compute`，成功 200，失败仍用统一信封。

请求：

~~~json
{
  "user_id": "42",
  "items": [
    { "item_id": "4f5d2b8e-06dc-4bc2-a3c0-0a3d7f6e9b11", "word_id": "w_00000042", "rating": "easy", "hint_level": "none", "stability": null, "difficulty": null, "elapsed_days": 0, "reviewed_at": "2026-12-19T02:03:04.000Z" },
    { "item_id": "5d6e3c9f-17ed-4cd3-b4d1-1b4e8f7fa0cc", "word_id": "w_00000043", "rating": "hard", "hint_level": "none", "stability": 4.5, "difficulty": 6.2, "elapsed_days": 3, "reviewed_at": "2026-12-19T02:04:16.000Z" }
  ]
}
~~~

| 字段 | 类型 | 规则 |
|---|---|---|
| top `user_id` | number \| string | 必填；与旧单条同；同用户参数只取一次，整批共用同一 `model_kind`/`params_version` |
| `items` | array | 必填，长度 **1..50**（按服务端上限；srs 每 plan 最多 N≤50）；空数组、>50 → 400/10001 |
| `item_id` | string | 必填，1..200 字符且非空白，**批内不重复**；srs 传对应的 `study_attempts.operation_id`，不改写；响应按同序回显 |
| `word_id` | string \| number \| null | 可选，仅传值不改计算；srs 传 `w_…` |
| `rating` | string | 必填，严格 `again | hard | good | easy` 四档（**不接受数字或 null**）；srs 已把 choice/elapsed 派生的档位写入 attempt |
| `hint_level` | string | 可选，默认 `none`，只允许 `none/l1/l2/l3`；新 srs 恒 `none` |
| `stability` / `difficulty` | number \| null | 可选，有限数（拒绝 NaN/Inf）；`null` = 首评按初始公式，有 stability 时 difficulty 同传；**给了 stability 必须给 elapsed_days**，否则整批 400/10001 |
| `elapsed_days` | integer \| null | 可选，`&lt;0` 按 0 处理；review 由 srs 算距上次复习天数；first_recall 传已给的 null/0 |
| `reviewed_at` | string \| null | UTC RFC3339，**srs 传 attempt.created_at**；仅作为该条调用输入/留痕，不是结算时间 |
| 其它字段 | — | 每项 **`extra=forbid`**，含 `choice`/`elapsed_ms` 等会整批 400/10001；顶层也只收 `user_id`/`items` |

响应 `data`：

~~~json
{
  "model_kind": "universal",
  "params_version": "v1",
  "results": [
    { "item_id": "4f5d2b8e-06dc-4bc2-a3c0-0a3d7f6e9b11", "next_interval_days": 7, "new_stability": 8.2956, "new_difficulty": 1.0, "retrievability": null },
    { "item_id": "5d6e3c9f-17ed-4cd3-b4d1-1b4e8f7fa0cc", "next_interval_days": 7, "new_stability": 7.3155, "new_difficulty": 2.1109, "retrievability": 0.9468 }
  ]
}
~~~

- `results` 与 `items` **同长度、同顺序**，每项只多 `item_id` 与 `next_interval_days/new_stability/new_difficulty/retrievability`；`retrievability` 每项 `stability=null` 时为 null；`model_kind/params_version` 只在顶层。
- 每项走与 `/fsrs/compute` 完全相同的 FSRS 函数/公式（新稳定度/难度四舍五入 6 位由 train 负责）；参数与元数据**一次加载**（`get/kind_of/version_of` 各一次），逐条请求顺序计算，不能调 N 次单条。
- **整批原子拒绝**：任何一条字段/评分/数值/FSRS 输入非法、重复 `item_id`、空/超过 50 → 整批 `400/10001`，`data:null`，**绝不返回部分 results**。参数加载失败/不存在/内部错 → `500/90001`；缺 token 401，scope 错 403。全部校验通过前不产生任何写（train 此接口只读，不写参数/模型/任务表）。同一请求可安全重试。
- 新 srs 只走本批接口；旧单条 `/fsrs/compute` 仅兼容保留，不得回退成 N 次循环。srs 收到非 2xx、超时、任何格式缺项/乱序/空结果 → 整批 503/90002 回滚整条 answer。

### 5.2 `POST /train/internal/models/import` 字段定义

离线 trainer（GPU 机）唯一能碰 `svc_train` 的入口，见 [07-fsrs-architecture.md](07-fsrs-architecture.md) §4、§6。

请求：

```json
{
  "user_id": "u_000001",
  "algorithm": "FSRS-6",
  "weights": null,
  "holdout_rmse": 0.2312,
  "baseline_rmse": 0.2487,
  "review_count": 431,
  "word_count": 96,
  "span_days": 15,
  "data_until": "2026-12-15T20:00:00.000Z",
  "git_sha": "9a0f81f",
  "trained_at": "2026-12-16T02:14:00.000Z"
}
```

> `weights` 实际是 21 个浮点数，此处用 `null` 占位以免文档里写出不合法的 JSON。

约束：

- `weights` 必须恰好 **21** 个，且逐项落在 py-fsrs 的 `LOWER/UPPER_BOUNDS` 内，否则 `400 / 10001`
- 落库**在一个事务里**同时写 `user_fsrs_models`（`is_active = false`）和 `training_tasks`
- **不启用**。启用只能走 `POST /fsrs/model/switch`
- `holdout_rmse > baseline_rmse` 时仍允许入库，但 `model/switch` 应拒绝启用

### 5.3 参数候选与模型切换（增补，评审 #3/#4）

> 本节为**增补**：`PUT/DELETE /train/params/{user_id}` 与 `POST /train/fsrs/model/switch` 的实现口径。

**参数状态机**：写入 = 入库候选（`user_fsrs_models.is_active = false`）+ 同事务入队 `training_tasks(status='pending')`；
**入库不等于启用**，启用必须显式 `model/switch`。

`PUT /train/params/{user_id}` 请求（`weights` 必填 21 个；其余可选，仅用于入队训练任务）：

```json
{ "weights": [0.212, 1.2931, 2.3065], "version": "v1", "review_count": 431, "word_count": 96, "span_days": 15 }
```

> `weights` 实际 21 个浮点数，此处截断展示。

响应：`{"user_id": "u_000001", "model_kind": "universal", "is_active": false, "version": "v1"}`——写入后仍是通用模型。

`POST /train/fsrs/model/switch` 请求：

```json
{ "user_id": "u_000001", "kind": "personalized" }
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `kind` | string | `personalized` 启用已入库的候选；`universal` 回退通用参数 |

响应：`{"user_id": "u_000001", "model_kind": "personalized", "is_active": true}`。

- 切 `personalized` 但该用户没有候选模型行 → `404 / 40001`
- 写入总开关 `TRAIN_PARAM_WRITE_ENABLED=false`（生产锁）时，PUT / DELETE / switch / import 一律 `403 / 40005`

## 6. read-service（前缀 `/read`）

阅读侧服务：文章列表/详情、生词率、画布、划词、加生词本、LLM 语法拆分。字段以本节为准；算法与内部实现见
[services/read-service/design/阅读服务-后端设计稿.md](../historyDesign/services/read-service/design/阅读服务-后端设计稿.md)。

| 方法 | 路径 | 说明 | 阶段 | 状态 |
|---|---|---|---|---|
| GET | `/articles` | 文章列表（推荐 / 最新排序，含生词率） | P0 | ✅ |
| GET | `/articles/{article_uid}` | 文章详情（正文 + 画布版本） | P0 | ✅ |
| GET | `/articles/{article_uid}/report` | 阅读前报告（生词率、生词预览） | P0 | ✅ |
| GET | `/articles/{article_uid}/new-word-rate` | 实时算生词率（跳缓存） | P0 | ✅ |
| GET | `/articles/{article_uid}/canvas` | 取画布状态 | P0 | ✅ |
| PUT | `/articles/{article_uid}/canvas` | 保存画布（整包覆盖，`base_version` 乐观锁） | P0 | ✅ |
| POST | `/articles/{article_uid}/lookup` | 划词查询（返 word-service 简版对象） | P0 | ✅ |
| POST | `/articles/{article_uid}/notebook` | 一键加生词本（逐条调 srs） | P0 | ✅（2026-12-16 srs 生词本实现上线，见 §4.2） |
| GET | `/healthz` | 探活，不查库 | 运维 | ✅ |
| GET | `/readyz` | 就绪，含一次 DB ping | 运维 | ✅ |
| POST | `/articles/import` | 粘贴文本导入 | P1 | ⬜ |
| GET | `/articles/{article_uid}/grammar` | 取语法拆分整层（L2） | P2 | ✅ 2026-12-18 已部署 |
| POST | `/articles/{article_uid}/grammar/parse` | 对当前整句 / 整段选区调 LLM 拆分并替换相交旧项 | P2 | ✅ 2026-12-18 已部署 grammar-v1；2026-12-21 已部署 grammar-v2 千问适配并通过真实解析验收；2026-12-22 已实现 grammar-v3 后端（PR #103 已合并），未部署 |
| DELETE | `/articles/{article_uid}/grammar/items/{item_id}` | 删除一条 L2 拆分（幂等） | P2 | ✅ 2026-12-18 已部署 |

**鉴权**：除 `/healthz`、`/readyz` 外全部要求 `Authorization: Bearer <user access token>`
（`token_use=user`；`sub` 必须是正纯数字 user id，不接受 `u_` 前缀或旧 `access` token_use）。
缺头 / 格式错 / 验签失败 → `401` + `20001`；过期 → `401` + `20002`；带 service token 调用户接口 → `403` + `30001`。

**通用约定**：

- 信封沿用 §0.2；错误体在 `data: null` 之外可能带 `details`（参数校验失败时是 zod issues 数组，不保证稳定，不要解析）。
- `article_uid` 形如 `a_` + 6~9 位数字；格式不符 → `400` + `10001`，不存在 → `404` + `40401`。
- 时间一律 ISO 8601 UTC 字符串（`2026-12-15T12:00:00.000Z`），字段名一律 snake_case。
- 本服务错误码：

| code | HTTP | 含义 |
|---|---|---|
| `10001` | 400 | 参数 / 载荷不合法 |
| `10002` | 400（画布超 256KB 时 413） | 批量或体积超限 |
| `20001` | 401 | 未认证 / token 无效 |
| `20002` | 401 | access token 已过期 |
| `20005` | 429 | 限流 |
| `30001` | 403 | 权限不足（如非 user token） |
| `40401` | 404 | 资源不存在 |
| `40901` | 409 | 画布版本冲突，`data` 为服务端最新画布 |
| `90001` | 500 | 内部错误（message 带 `request_id`） |
| `90002` | 503 | 依赖不可用（如数据库 ping 失败） |
| `90003` | 502 | 下游服务（word / srs）超时或 5xx |
| `90004` | 502 | 语法拆分失败：LLM 超时 / 上游异常 / 输出校验失败 / 请求中止（见 §6.8） |

### 6.1 `GET /read/articles`

| 参数 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `level` | string | 全部 | 可重复或逗号分隔：`easy` / `moderate` / `challenging` / `hard`；非法值 → `10001` |
| `page` | int ≥1 | `1` | 页码 |
| `page_size` | int 1–50 | `20` | 每页条数 |
| `sort` | enum | `recommended` | `recommended`（推荐序）/ `newest`（`created_at` 倒序） |

响应 `data`：

```json
{
  "items": [
    {
      "article_uid": "a_000012",
      "title": "The Old Man and the Sea (excerpt)",
      "level": "moderate",
      "word_count": 842,
      "distinct_lemma_count": 356,
      "new_word_count": 21,
      "new_word_rate": 0.0589,
      "readability": "moderate",
      "in_comfort_band": false,
      "author": "Ernest Hemingway",
      "source_url": "https://example.com/a",
      "license": "public-domain",
      "has_canvas": true,
      "estimated_minutes": 7
    }
  ],
  "total": 55,
  "page": 1,
  "page_size": 20,
  "cache": { "degraded": false, "computed_at": "2026-12-15T12:00:00.000Z" }
}
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `items[]` | array | 当前页文章 |
| `total` | int | **筛选后的全量条数**（不是分页数）；列表在应用层排序后切页 |
| `cache.degraded` | bool | `true` 表示本次生词率走了降级口径（srs 不可用），见 §6.10 |
| `cache.computed_at` | string | 生词率计算时刻 |

`items[]` 单元素：

| 字段 | 类型 | 说明 |
|---|---|---|
| `article_uid` | string | 文章对外 id |
| `title` | string | 标题 |
| `level` | string \| null | 文章自身难度（库字段，可能为空） |
| `word_count` | int | 正文词数 |
| `distinct_lemma_count` | int | 去重词元数（生词率分母） |
| `new_word_count` | int | 生词词元数（分子） |
| `new_word_rate` | number \| null | 生词率 0–1；**空文章为 `null`，不是 0** |
| `readability` | string \| null | 按生词率分级，`null` 仅当 `new_word_rate` 为 `null` |
| `in_comfort_band` | bool | 是否落在推荐带（默认 2%–5%） |
| `author` / `source_url` / `license` | string \| null | 来源元数据 |
| `has_canvas` | bool | 当前用户是否已有该篇画布 |
| `estimated_minutes` | int | `max(1, ceil(word_count / 130))`；空文章为 `0` |

**排序规则**（`sort=recommended`，逐级比较，写死为实现口径）：

1. 落在舒适带（2%–5%）的排前；
2. 生词率离 3.5% 越近越靠前（`new_word_rate` 为 `null` 时按 100% 参与比较）；
3. 分级越易越靠前（easy → moderate → challenging → hard）；
4. 词数越少越靠前；
5. `article_uid` 升序保证稳定。

### 6.2 `GET /read/articles/{article_uid}`

无 query 参数。响应 `data`：

| 字段 | 类型 | 说明 |
|---|---|---|
| `article_uid` | string | |
| `title` | string | |
| `level` | string \| null | |
| `word_count` | int | |
| `author` / `source_url` / `license` | string \| null | |
| `created_at` / `updated_at` | string | 文章元数据时间 |
| `body` | object | `body_json` v1，**原样透传**（不做裁剪，避免画布坐标错位） |
| `canvas_version` | int | 当前用户画布版本；`0` 表示还没有画布 |
| `canvas_updated_at` | string \| null | 画布最后保存时间；无画布为 `null` |

`body` v1（唯一权威结构，见 `03-db-schema.md` 的 `articles.body_json`）：

```json
{
  "version": 1,
  "paragraphs": [
    {
      "sentences": [
        {
          "text": "He was an old man who fished alone.",
          "tokens": [
            { "text": "He", "start": 0, "end": 2, "lemma": "he", "word_uid": null },
            { "text": "fished", "start": 17, "end": 23, "lemma": "fish", "word_uid": "w_00000123" }
          ]
        }
      ]
    }
  ]
}
```

- `tokens[].start` / `end` 是**相对所属 `sentence.text`** 的字符下标，左闭右开；`lemma` 必填，`word_uid` 可空（词库没有该词形）。
- `paragraphs` / `sentences` / `tokens` 缺省为空数组；结构不合法时服务端按空文章处理（生词率为 `null`），不返回 500。

### 6.3 `GET /read/articles/{article_uid}/report`

阅读前报告：一次性给出分级、时长与生词预览。

| 参数 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `preview_limit` | int 1–50 | `24` | 预览词条数上限 |

响应 `data`：

| 字段 | 类型 | 说明 |
|---|---|---|
| `article_uid` | string | |
| `word_count` | int | |
| `distinct_lemma_count` / `new_word_count` | int | 同 §6.1 |
| `new_word_rate` | number \| null | 空文章为 `null` |
| `readability` | string \| null | |
| `in_comfort_band` | bool | |
| `estimated_minutes` | int | |
| `preview_limit` | int | 回显实际生效的上限 |
| `preview[]` | array | 生词预览，按出现次数降序、同频按 lemma 字典序 |
| `preview_truncated` | bool | `new_word_count > preview_limit` |
| `preview_degraded` | bool | 拉 word-service 失败时为 `true`，此时 `preview` 为空 |
| `degraded` | bool | srs 不可用导致生词率降级（§6.10） |
| `degraded_reason` | string | 仅降级时出现，固定 `srs_unavailable` |
| `partial_counts` | null | 仅降级时出现，保留字段 |

`preview[]` 单元素（字段取自 word-service 简版对象，见 §1 `WordRef`）：

| 字段 | 类型 | 说明 |
|---|---|---|
| `word_id` | string | `w_` + 8 位数字 |
| `lemma` | string | 词元 |
| `phonetic_uk` / `phonetic_us` | string \| null | 音标 |
| `pos` | string \| null | 词性 |
| `gloss_zh` | string \| null | 中文简释 |
| `occurrences` | int | 本文出现次数 |

### 6.4 `GET /read/articles/{article_uid}/new-word-rate`

实时生词率，**跳过缓存**（供阅读中动态刷新用）。响应 `data`：

| 字段 | 类型 | 说明 |
|---|---|---|
| `article_uid` | string | |
| `distinct_lemma_count` | int | 分母：去重词元数（含 OOV） |
| `new_word_count` | int | 分子：生词词元数 |
| `new_word_rate` | number \| null | 空文章为 `null` |
| `readability` | string \| null | |
| `oov_lemma_count` | int | 词库里查不到的词元数（一律计为生词） |
| `unknown_state_lemma_count` | int | 词库有、但用户无学习状态的词元数 |
| `failed_lemma_count` | int | 状态里 `last_result=again` 的词元数 |
| `computed_at` | string | 计算时刻 |
| `degraded` | bool | srs 不可用时 `true` |
| `degraded_reason` | string | 仅降级时出现，固定 `srs_unavailable` |

### 6.5 画布：`GET` / `PUT /read/articles/{article_uid}/canvas`

只存**文字锚点**，不存像素坐标。坐标为 `{para_idx, sentence_idx, char_start, char_end}`，其中
`char_start` / `char_end` 相对 `sentence.text`，左闭右开；越界或 `sentence_idx` 不存在 → `10001`。

`GET` 响应 `data`：

| 字段 | 类型 | 说明 |
|---|---|---|
| `canvas_version` | int | `0` 表示尚无画布（此时其余字段是空画布默认值，不是 `null`） |
| `annotations` | object | `{version: 1, items: []}`；`items` 见下 |
| `view_state` | object | 前端自用视图状态（滚动位置、缩放等），服务端不校验内容 |
| `updated_at` | string \| null | 无画布为 `null` |

`PUT` 请求体：

| 字段 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `base_version` | int ≥0 | ✅ | 客户端持有的版本；首次保存传 `0` |
| `annotations` | object | ✅ | 整包覆盖，`{version: 1, items: [...]}` |
| `view_state` | object | ⬜ | 缺省 `{}` |

成功响应 `data`：`{ "canvas_version": 3, "updated_at": "2026-12-15T12:00:00.000Z" }`（版本 +1）。

版本不匹配 → `409` + `40901`，**`data` 直接是服务端最新画布**（结构与 `GET` 一致），客户端据此合并后重试，
不要整包覆盖、也不要弹「保存失败」了事。

`annotations.items[]` 单元素：

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | string 1–64 | 客户端生成的稳定 id |
| `type` | enum | `highlight` / `underline` / `circle` / `note` / `connector` / `pen` |
| `color` | enum | `yellow` / `green` / `blue` / `pink` / `purple` / `red` / `orange` |
| `range` | 坐标 | 高亮 / 下划线 / 圈选的目标区间 |
| `anchor` | 坐标 | `note` 的锚点（取 `char_start`） |
| `from` / `to` | 坐标 | `connector` 的两端 |
| `points` | 坐标数组 | `pen` 的轨迹点（用 `char_start`） |
| `text` | string ≤2000 | `note` 的正文 |

 约束：`items` ≤ 2000 条；序列化后 ≤ 256KB（超限 → `10002`，超过大小上限时 HTTP 状态为 `413`）。
 未知字段透传不报错（前向兼容），但服务端只校验上述字段。

### 6.6 `POST /read/articles/{article_uid}/lookup` —— 划词

请求体：`{ "form": "running" }`（trim 后 1–64 字符，否则 `10001`）。

响应 `data`：

| 字段 | 类型 | 说明 |
|---|---|---|
| `form` | string | 回显归一化后的查询词 |
| `word` | object \| null | word-service 简版对象（字段见 §1 `WordRef`）；查不到为 `null` |
| `matched` | object[] | word normalize 的候选数组（可能为 `[]`）：每项 `{word_id, lemma, hit: "lemma"|"form", form_type: string|null, freq_band: string|null, freq_rank: number|null, is_lemma: boolean}` |
| `ambiguous` | boolean | word normalize 的歧义标记 |
| `found` | bool | 等价于 `word !== null` |

word-service 不可用或超时 → `502` + `90003`（**本端点不降级**：划词拿不到释义就该失败，不要返回空壳）。

### 6.7 `POST /read/articles/{article_uid}/notebook` —— 一键加生词本

请求体：`{ "word_ids": ["w_00000123", "w_00000124"] }`

- `word_ids` 1–20 条，重复项自动去重；格式必须是 `w_` + 8 位数字；超过 20 条 → `400` + `10002`。
- 逐条用 read 自己的 `ServiceTokenProvider` 服务 token 调 srs internal add（scope `srs:notebook:write`，不再透传用户 Authorization），**部分失败不影响整体**：整包仍返回 `200`。
- 2026-12-16 srs 生词本表与 4 条路由已实现上线（§4.2、[docs/core/05 §1.13](https://github.com/Taler97/retain-the-word/blob/cf8224d0c2447faf5354a6f0fc1cde70eb62062a/docs/05-progress.md#113-srs-service-生词本实现上线与真实数据验收2026-12-16)），501 阻塞已解除；当前失败项由 srs 返回真实错误。加入生词本不创建 `user_words`/`review_records`，不写 FSRS 字段；但 active 收藏会自动成为后续新建每日计划的新词优先候选（到期复习先排、单次最多 N/2、今天已生成的计划不改、不保证次日；见 [31 设计稿](../design/31-生词本接入学习闭环设计稿.md)）。

响应 `data`：

| 字段 | 类型 | 说明 |
|---|---|---|
| `added` | string[] | 成功加入的 word_id |
| `failed[]` | array | 失败项：`{word_id, code, message}`，`code` 是上游错误码（本服务未能归类时为 `90003`） |
| `total` | int | 去重后的请求条数 |
| `succeeded` | int | `added.length` |

### 6.8 语法拆分（L2）：`GET` / `POST` / `DELETE`

三条路由（均要求用户 token，文章不存在 → `404` + `40401`）：

- `GET /read/articles/{article_uid}/grammar`
- `POST /read/articles/{article_uid}/grammar/parse`，请求体 `{ "text": "...", "anchor": { "start": ..., "end": ... } }`
- `DELETE /read/articles/{article_uid}/grammar/items/{item_id}`（无请求体）

**位置与选区**：位置为 `{para_idx, sentence_idx, offset}`，三个字段都是非负 JSON 整数；`offset` 相对所属
`sentence.text`，按 JavaScript 字符串 UTF-16 code unit 计数（与 `body_json` 的 token 下标一致）。`anchor` 是
`{start, end}`，要求 `start < end`。v1 只接受**同一段内的一整个句子**，或**一整个段落**（该段第一句
`offset=0` 到末句 `offset=sentence.text.length`）；半句、任意连续两句、跨段均 `400` + `10001`。

服务端对选区按阅读顺序直接拼接 `sentence.text`（**不插入额外空格、不 trim**），并与提交的 `text` 做
逐字符比较；不一致 → `400` + `10001`。合法选区的 `text.length` 必须为 1–2000 个 UTF-16 code unit，超过
2000 → `400` + `10002`。校验失败不调用模型、不写 L2。

**整层响应 `data`**（三个路由成功时均返回，写操作返回写后整层）：

```json
{
  "version": 1,
  "parser_version": "grammar-v2",
  "items": [
    {
      "item_id": "g_0123456789abcdef0123456789abcdef",
      "anchor": {
        "start": { "para_idx": 0, "sentence_idx": 0, "offset": 0 },
        "end": { "para_idx": 0, "sentence_idx": 0, "offset": 18 }
      },
      "text_hash": "64-lowercase-hex-sha256",
      "parser_version": "grammar-v2",
      "translation_zh": "狗跑得很快。",
      "labels": [{ "tag": "主语", "start": 0, "end": 3 }]
    }
  ],
  "stale_item_count": 0
}
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `version` | int | 层结构版本，固定 `1` |
| `parser_version` | string | 当前解析器版本（当前 `grammar-v2`）；与词表、输出结构、prompt、模型绑定（模型为 `qwen3.8-flash`） |
| `items` | array | 当前有效的 L2 项，按 `(anchor.start, anchor.end, item_id)` 升序 |
| `items[].item_id` | string | 服务端生成，`g_` + 32 位小写 hex；对外不暴露数据库自增 `id` |
| `items[].anchor` | 坐标 | 规范化后的选区（字段同上） |
| `items[].text_hash` | string | 对选区 `text` 的 UTF-8 字节做 SHA-256 的 64 位小写 hex |
| `items[].parser_version` | string | 该结果生成时的解析器版本 |
| `items[].translation_zh` | string | 选区的中文翻译，trim 后非空 |
| `items[].labels` | array | 语法标签：`{tag, start, end}`；`start` / `end` 相对该 item 的 `text`，左闭右开 |
| `stale_item_count` | int | 库中被正文变化 / 旧解析器版本 / 损坏结果淘汰的当前用户行数；不返回其旧内容 |

- `tag` 为封闭词表：`主语`、`谓语`、`宾语`、`定语`、`状语`、`补语`、`表语`、`系动词`、`主语从句`、`宾语从句`、
  `表语从句`、`同位语从句`、`定语从句`、`状语从句`。不接受泛化的 `从句` / `短语` 或额外层级字段。
- 模型结果必须严格为 `{translation_zh, labels}`，`labels` 最多 200 条；每题 `start` / `end` 为整数且
  `0 <= start < end <= text.length`，切片须含非空白文本、边界不能切开英文单词（可在连字符 / 标点处断开）。
  同一 `(start,end)` 只能有一条标签；任意两条须不相交或一个完整包含另一个，不能交叉。通过后服务端按
  `(start 升序, end 降序, tag)` 规范化排序。
- GET 按当前正文重建每个 anchor 文本，只有 `parser_version` 为当前版本、重建文本的 hash 与 `text_hash`
  一致且结果仍通过校验的行进入 `items`；其他行只计入 `stale_item_count`。GET 不调模型、不写库。
  前端只看 `stale_item_count > 0` 提示重新拆分，不自行校验 hash。
- POST 的共享缓存按 `(text_hash, parser_version)` 跨用户复用且无过期时间；命中合法缓存不调模型，坏缓存按未命中
  处理并由合法新结果覆盖。未命中时使用 OpenAI 兼容 Chat Completions、固定 `qwen3.8-flash`（`grammar-v2`），
  请求带 `enable_thinking: false`、`temperature: 0`、强制 `response_format: {"type":"json_object"}`；只发送静态
  system prompt 和本次 `text` 派生的 user 消息（原文、词元下标与可用边界整数；不带全文、用户信息或历史）。
  首次 2xx 且 content 非空时最多调用一次模型；仅当 content 不是合法 JSON 或未通过输出校验时，追加首次原文
  （assistant）与校验错误（user）再调用一次，合计最多 2 次，两次共享同一 20 秒 deadline 且不重置。非 2xx、缺
  key、网络错误、超时、请求中止、无 content 均不重试，也不流式；两次仍失败 → `502` + `90004`，不写 L2。
- 写 L2 时，服务端在同一用户 × 文章的事务内重新读取正文并校验 anchor；重新验证失败、请求已中止均不写
  L2。成功时删除该用户 × 文章下所有与新区间相交的旧项（含旧解析器版本），保留不相交项，再插入新项。
  共享合法缓存可能已在 L2 事务失败前写入，这是文本级可复用结果，不属于用户数据。不同用户的项互不可见。
- DELETE 只匹配 `user_id + article_id + item_id`；item 不存在或不属于当前用户时同样返回 `200` 与当前整层，
  不泄露是否存在。删除不碰共享缓存、L1 画布与正文，也不改变 `canvas_version`。
- 超时：一次 parse 的 LLM 调用总预算默认 20 秒（`GRAMMAR_LLM_TIMEOUT_MS`，允许 100–23000ms；最多两次调用共享
  同一 deadline 与 `AbortSignal`，纠错不重置预算）；parse 路由处理器上限 25 秒。
  任一超时或请求中止按 `502` + `90004` 返回（若连接仍可写）。网关 `/read/` 超时保持 30 秒。

### 6.9 未实现端点（P1）

`POST /read/articles/import`（粘贴导入）尚未实现，字段与错误码在实现落地时补进本节；当前调用方按
`404` 处理即可。旧 `POST /read/articles/{article_uid}/sentences/{idx}/parse` 占位已由 §6.8 取代并移除。

### 6.10 生词率口径（唯一实现点 `services/read-service/src/domain/rate.ts`）

- **分母**：文章去重后的 lemma 数，**包含词库查不到的 OOV**（用 `lemma_index` 当分母会系统性低估）。
- **分子**：用户没有学习状态的词元 + 状态为 `last_result=again` 的词元；`hard` / `good` / `easy` 都算「已学」。
- 状态来自 srs-service `POST /srs/internal/states/batch`（service token `srs:states:read`，按 user_id + word_ids 批量取），结果缓存 60s（`RATE_CACHE_TTL_MS`）。
- **降级**：srs 不可用时按上界口径（全部算生词）返回，并置 `degraded: true, degraded_reason: "srs_unavailable"`；
  `/new-word-rate` 同样降级，不报错。
- **分级**（边界右闭，PRD §4.3）：`≤3%` easy、`≤7%` moderate、`≤12%` challenging、`>12%` hard；`new_word_rate` 为 `null` 时分级为 `null`。
- **推荐带**（PRD §4.1，待 B-3 拍板）：2%–5%，常量为 `RECOMMEND_BAND`，改区间只改这一处。

### 6.11 探活

| 端点 | 响应 `data` | 失败 |
|---|---|---|
| `GET /healthz` | `{"status":"ok","service":"read-service"}` | 进程不在即无响应 |
| `GET /readyz` | `{"status":"ready","db":"up"}`，含一次 DB `SELECT 1` | `503` + `90002` |

## 7. stats-service（前缀 `/stats`）

> 2026-12-16 设计已合并（[设计稿](../historyDesign/services/stats-service/design/stats-service-设计稿.md)，PR #63）并已实现部署。P0 已交付 `/today` 与 `/learning/curve`；P1 `/review/forecast` 字段已冻结但不在 P0 交付。v2 起日指标与 streak 数据源改为 SRS `study_attempts`（§4.3），不再用 `review_records` 推断；口径见 §7.2/§7.3。

| 方法 | 路径 | 阶段 | 说明 |
|---|---|---|---|
| GET | `/today` | P0 | 今日概览，字段见 §7.2 |
| GET | `/learning/curve` | P0 | 长期学习曲线 + 当前掌握度分布，见 §7.3 |
| GET | `/review/forecast` | P1 | 未来 7 天到期量，见 §7.4；P0 不实现 |
| GET | `/reading` | P1，⛔阻塞 | 数据源未就绪，**未冻结字段、不注册路由**，见 §7.5 |
| GET | `/model/effect` | P2，⛔阻塞 | 无可用标识与模型，**未冻结字段、不注册路由**，见 §7.5 |

`stats-service` 只通过内部接口拉数据聚合，不写业务库；P0 也不读写自己的 `svc_stats.daily_snapshots`，现算不落快照（见 [DB §6](03-db-schema.md#6-svc_stats统计服务库)）。未实现的保留路径不返回 HTTP 200 的空壳，路由不注册（按 §6.9 的 404 处理）。

### 7.1 鉴权、时区与错误

- 全部需 `Authorization: Bearer <user access token>`；用户 id 只取验签后正十进制 `sub` 对应的数字（`token_use=user`）。不接受 `X-User-Id`、query/body 的 `user_id`。无 token / 非法 → `401` `20001`，过期 → `401` `20002`。
- 可选 `X-User-TZ` 是 IANA 时区名；缺失或非法回落 `STATS_DEFAULT_TZ`（默认 `Asia/Shanghai`），与 SRS 的回落一致；响应 `timezone` 是实际解析结果。`date/from/to` 均为该时区的本地日期，日界用 IANA 时区把本地零点换 UTC，不用固定 +8。
- 响应统一信封，时间戳 `computed_at` 是 UTC RFC3339 毫秒。未知/多余 query、非法 `days` → `400` `10001`。SRS 超时、非 2xx 或不符合契约 → `502` `90003`，**不得**降级返回 0 或旧数据；真实空数据才返回 0 / `null`。
- `streak_days` 与 SRS `/srs/streak.current` 同口径：按上述时区把任一**已接受学习动作**的 `created_at` 分日去重（统一 v3：`first_recall`、`review`、pending 的正常 `answer`（阶段仍标 first_recall/review）和 `quick_known`/`instant` 都算）；今天活跃则从今天往前数连续日，否则昨天活跃则从昨天往前数，都不活跃为 0。无效请求、compute 失败回滚的动作与未进入学习不产 attempt，不算活跃。

### 7.2 GET `/stats/today`

无 query（仅通用头和可选 `X-User-TZ`）。`date` 是 `computed_at` 的本地日期。`data`：

```json
{
  "date": "2026-12-16",
  "timezone": "Asia/Shanghai",
  "new_learned": 20,
  "reviewed_count": 3,
  "correct_rate": 0.6667,
  "streak_days": 4,
  "mastered_count": 31,
  "computed_at": "2026-12-16T12:20:00.000Z"
}
```

| 字段 | 类型 | 定义 |
|---|---|---|
| `date` | string | 本次响应对应的本地日期 `YYYY-MM-DD` |
| `timezone` | string | 解析后的 IANA 时区 |
| `new_learned` | integer | 当日 `stage == first_recall` 的已接受 study_attempt 覆盖的不同 `word_id` 数（含首评 `again`；只学完未首评不算，`quick_known` 不算） |
| `reviewed_count` | integer | 当日 `stage == review` 的已接受 study_attempt 条数（含 `again` 和最终通过；`learn`/`first_recall`/`quick_known` 不进） |
| `correct_rate` | number\|null | `reviewed_count == 0` 时 `null`；否则其中有效 `rating != "again"` 的占比，四舍五入（ROUND_HALF_UP）到 4 位小数；`again` 不算对，首评与 `quick_known` 不进分子分母 |
| `streak_days` | integer | §7.1 的当前连续天数（任一已接受 study_attempt，全部历史，按该时区） |
| `mastered_count` | integer | 当前 SRS states 中 `mastery == "mastered"` 的已学词数（全史当前状态，不随当日窗口变） |
| `computed_at` | string | 本次实时计算时刻，UTC RFC3339 毫秒 |

没有 `study_minutes` / `completion` / `memory_retention`：无计时打点或公式，不以 0 或别名代替。统一流程 v3 中，失败结算回滚触发它的最后一条 answer，不会留下该条已接受 attempt；此前已接受的 pending normal attempt 保留并计入 attempted。`reviews/export` 只含成功 FSRS 迁移，不能拿它反推 attempted 次数。

### 7.3 GET `/stats/learning/curve`

Query：`days` 可选整数，默认 `30`，范围 `1–365`；越界或非法 → `400/10001`。`to` 是 `computed_at` 的本地日期，`from = to - (days-1)` 天。`data`（示例取 `days=2`；默认 30 时 `points` 有 30 项）：

```json
{
  "from": "2026-12-15",
  "to": "2026-12-16",
  "timezone": "Asia/Shanghai",
  "points": [
    {"date":"2026-12-15","new_learned":0,"reviewed_count":0,"correct_rate":null},
    {"date":"2026-12-16","new_learned":5,"reviewed_count":2,"correct_rate":0.5}
  ],
  "mastery_distribution": {"learning":12,"familiar":4,"mastered":1,"unknown":0,"total":17},
  "computed_at": "2026-12-16T12:20:00.000Z"
}
```

- `points` 恰有 `days` 项，含首尾、按日期升序、连续每个本地日期；没有记录的日期也为 `new_learned:0, reviewed_count:0, correct_rate:null`。每项日指标与 §7.2 同口径。
- `mastery_distribution` 是 `computed_at` 时的**当前**状态（不是历史求和，也不随 `days` 缩小范围），只含 SRS `states/batch` 返回的已学词（`fsrs_state != null`）：`learning`/`familiar`/`mastered` 直接取 `mastery`；`unknown` 收 `mastery == null` 或未知值；`total` 为四者之和。未学的 `new` 不在 states 里，不能凑进分布。
- 取数走现成内部接口：`GET /srs/internal/study-attempts/export`（scope `srs:attempts:export`，固定 `until=computed_at`，从 `1970-01-01T00:00:00Z` 起分页收齐记录，见 §4.3）供日指标和 streak；取其中 `stage ∈ {review, first_recall}` 的不同 `word_id` 作为查询候选（`learn` / `quick_known` 不查），用 `POST /srs/internal/states/batch`（scope `srs:states:read`，每次 ≤2000 个，数字 user_id）取当前状态。该接口**只返当前仍有 FSRS 状态的词**：`first_recall` 的 pending 可能尚无 `user_words`，历史词被秒了会清 `fsrs_state`；缺失单词是合法响应，只是不计入 `mastery_distribution`，不得把缺项判为 502。**不用**已 deprecated 的 `GET /srs/internal/states/{user_id}`，也不跨库。
- 两次上游调用之间可能发生并发复习：export 固定 `until`，states 是调用时的当前快照；响应不承诺跨服务事务，`computed_at` 只标生成时刻。P0 每次全历史读取是早期方案的已知代价；大规模后应由 SRS 设计聚合接口，不在 stats 保存错误时区的快照。

### 7.4 P1 GET `/stats/review/forecast`

P0 不实现；无 query，鉴权/时区同 §7.1。由当前 SRS states 的 `next_review_at` 实时算，不建表。`data`：`timezone`、`today`（本地日期）、`computed_at`、`overdue_count`、`buckets`（恰 7 项，按本地日期从今天到第 6 天，含首尾升序，每项 `{date,due_count}`）。

- `due_count` 是当前已学词中 `next_review_at` 落在该本地日窗口（本地 00:00 含至次日 00:00 不含）的数量。
- `overdue_count` 是 `next_review_at < 今天本地零点` 的数量（昨天及更早）；不算进任何 bucket。今天已过期但仍在今天窗口内的仍算今天 bucket。`next_review_at == null` 不计；第 8 天及以后不返回。

```json
{ "timezone":"Asia/Shanghai", "today":"2026-12-16", "overdue_count":2,
  "buckets":[{"date":"2026-12-16","due_count":5},{"date":"2026-12-17","due_count":0},{"date":"2026-12-18","due_count":1},{"date":"2026-12-19","due_count":0},{"date":"2026-12-20","due_count":0},{"date":"2026-12-21","due_count":0},{"date":"2026-12-22","due_count":0}],
  "computed_at":"2026-12-16T12:20:00.000Z" }
```

### 7.5 未冻结的保留路径（不交付）

- `GET /stats/reading`（P1，⛔）：read 当前不写 `reading_logs`，无 read 内部聚合接口和统计用 scope；文章 `estimated_minutes` 只是估算，不是实际阅读数据。字段与错误待 read 埋点及内部契约立好后另设计，不调用、不返回空壳。
- `GET /stats/model/effect`（P2，⛔）：`fsrs_version` 恒 null，个性化模型未启用，无法隔离训练/模型版本；等 SRS 样本版本标识、train 真实 active 模型版本、足够样本后再设计。无表。

## 8. 核心调用链路

### 8.1 每日学习主线
```
前端 → GET /srs/today（只读） / POST /srs/study/enter（建/恢复统一当日计划）
  srs → user-service 取设置（daily_remember_limit = 每日任务上限 N，计划抽取上限）
  srs → word-service 取卡片内容 / 频段
前端单词卡三选一：秒了 / 不认识 / 认识 → POST /srs/study/answer（choice, elapsed_ms, operation_id）
  instant → 跳过 + 秒杀名单（可 POST /srs/quick-known/{word_id}/restore 逐词恢复），计完成一项，不调 compute，不写 review_records
  unknown / known → again / easy / good / hard，只写 pending attempt；同词进入详情
  最后一条 answer（answered_count == total_items）→ 同一事务一次 POST /train/fsrs/compute-batch 结算该计划全部 pending 正常 attempts
    compute 失败 → 503/90002 且整条 answer 回滚；同 operation_id 重试（fail-closed）
  部分完成 → 计划时区次日 00:00 由 srs 常驻 sweeper 提交已完成 pending 子批；enter 到期补结；0 完成不调
前端 → GET /words/{word_id}（单词详细页）→ POST /srs/study/next（只置 done 并按队首推进，永不调 compute）
前端 → stats/today 与 stats/learning/curve
  stats → srs/internal/study-attempts/export → attempts；states/batch → mastery（缺当前状态合法，仅不计 mastery）
训练时（离线，GPU 机）：trainer → srs export reviews（仅实际 FSRS 迁移）→ trainer 产出 model.json → train-service 导入
```

旧 `/srs/study/learn-complete`、`/srs/study/grade`、旧 `POST /srs/study/quick-known` 已退役；单条 `/train/fsrs/compute` 仅保留旧兼容，新 srs 学习主链不调用。

### 8.2 阅读主线
```
前端 → read/articles/{id}/report
  read → word-service 词元归一
  read → srs 批量查学习状态判定生词
划词：read → word-service 取词详情
 加生词本：read → srs/internal/notebook/add（read 的 service token + srs:notebook:write；不直写库）
```

## 9. P0 最低落地接口清单（开工前必须跑通）

- auth: register, login, refresh, logout, logout-all, change-password, `/auth/me`, service-token, JWKS（introspect 可选）
- user: settings 读写、fsrs-model-status、internal settings
- word: `/{id}`, internal by-lemma, internal normalize, internal relations, internal batch
- srs: today, study enter/answer/next, quick-known list/restore, word-checklist get/complete/skip（flag `SRS_WORD_CHECKLIST_ENABLED` 默认关）, state, notebook add/list, internal states, internal reviews export（导出可先空实现）, internal study-attempts export
- train: fsrs params（从 `fsrs_params_universal` 读，已由 seeds 灌入）, fsrs compute-batch（统一 v3 批量，按 [06](06-fsrs.md)）, fsrs compute（旧单条兼容）
- read: articles, article detail, report, canvas get/put, lookup, notebook, new-word-rate
- stats: today, learning/curve

## 10. 枚举速查

| 枚举 | 值 |
|---|---|
| mastery | new, learning, familiar, mastered |
| rating | again, hard, good, easy |
| self_eval（已退役） | 旧 v1 自评；统一 v3 输入是 `choice`（instant/unknown/known）+ `elapsed_ms`，不接受 `self_eval`/`rating`/`hint_level`；`rating` 由服务端按用时派生 |
| word-checklist state | available, completed, skipped, unavailable |
| hint_level | none, l1, l2, l3 |
| relation_type | synonym, antonym, lookalike, derivative |
| readability | easy, moderate, challenging, hard |
| model_kind | universal, personalized |
| annotation_type（阅读画布） | highlight, underline, circle, note, connector, pen |
| annotation_color（阅读画布） | yellow, green, blue, pink, purple, red, orange |
| article_sort（`GET /read/articles`） | recommended, newest |
