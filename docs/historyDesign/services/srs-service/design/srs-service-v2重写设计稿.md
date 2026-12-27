# srs-service v2 重写设计稿

> 状态：**设计已合并；Go 实现 PR #58 已合并并于 2026-12-16 在 B 机部署**。本文保留设计时的依据与提案；实际实现、最终契约与已知限制以 [README](../../../../../services/srs-service/README.md)、[API](../../../../../services/srs-service/API.md)、[进度看板 §1.8](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#18-user-service--srs-service-v2-部署与上线验证2026-12-16) 为准。文中“草案/待评审/尚未落地/双读”等是设计时状态；user-service 已按 owner 决定直接切换并清理旧列（[user-service v2 设计稿](../../user-service/design/user-service-v2重写设计稿.md)）。
>
> 依据：[服务重写设计稿模板](../../../../design/_模板-服务重写设计稿.md)、[v2 跨库改造](../../../15-v2-跨库改造.md)、[数据库设计 v2](../../../14-数据库设计v2.md)、[API 契约](../../../../core/02-api-contract.md)、[SRS 决策与接口增补](../../../08-srs-决策与接口增补.md)、[前端接口冻结清单](../../../../core/09-前端接口冻结清单.md)。文中的新表、新路径、新字段是设计时提案；已生效口径以 [docs/02](../../../../core/02-api-contract.md) 和 [SRS API](../../../../../services/srs-service/API.md) 为准。
>
> **本轮实现口径（2026-12-16）**：测试不用 mock，跨服务直接连真实运行的服务；当前没有用户学习数据，先不验证数据迁移和真实学习数据。优先保证各服务间连通、让前端可联调；完整行为与故障矩阵仍按 §6 后续补齐。
>
> **2026-12-16 生词本增量（已获批准并实现）**：本文关于生词本扩展表/Q3/Q4 的提案已收敛为独立 [srs-notebook-设计稿](srs-notebook-设计稿.md)（D1–D9、DDL、公开/内部接口、验收、rollback）。owner 已批准，`notebook_entries` 已建表，4 条路由上线，read 已改 service-token internal add；真实网关验收 69/69 见 [docs/05 §1.13](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#113-srs-service-生词本实现上线与真实数据验收2026-12-16)。本段之前的设计时提案和“待评审/未批/未定”等状态均作历史；现行边界（D2/D6：只收藏、不进入复习队列）以独立设计稿/README/API 为准。

## 0. 元信息

| 项 | 值 |
|---|---|
| 主题 | srs-service 对齐 v2 的 Go 重写设计 |
| 作者 | lead |
| 日期 | 2026-12-16 |
| 服务 | srs-service（涉及 word-service、user-service、auth-service、train-service、read-service 的衔接） |
| 依据 | 上列文档与各服务当前代码；auth 契约另核对了 [auth-service API](../../../../../services/auth-service/API.md) |
| 状态 | 设计已合并，实现见 [README](../../../../../services/srs-service/README.md) |
| 设计时事实 | 数据库已是 v2 的 4 张表（`books`、`user_words`、`review_records`、`daily_draws`）+ 8 本 seed；[进度看板 §2](../../../../core/05-progress.md) 的 srs 行标明代码仍是 v1 Python，B-10/B-12 未关闭 |

## RFC 摘要

1. **要解决什么问题**：srs-service 的 Python 过渡实现仍按 v1 的 10 张表工作（`user_books`、`book_words`、`learning_states`、`daily_draw_words`、`sessions`、`notebook_entries`），与已落地的 v2 四表、`w_…` / `b_…` / `u_…` 等字符串 ID、词频由 word-service 提供、统一 auth 不相容。
2. **方案**：按既定选型用 Go（chi + pgx/sqlc）重写；只依赖 v2 四表，另按 v2 设计的扩展位补一张本服务自有的生词本表；废弃服务端会话表，新词用 `daily_draws.cursor`，复习每次取当前到期集合；认证改为 auth-service JWKS 本地验签 + service token；评分只经 train-service compute，失败按约定降级。砍掉自造 JWT、可绕过内部鉴权头、fake-compute 后门。
3. **影响面**：word internal batch 要补频段；user-service 要补 `current_book_uid` 并成为当前单词书的唯一来源；read-service 不能再带旧头或用用户接口写生词本；auth 要分配出站 scope；前端要改 ID、去掉 session_id/expires_at，按 cursor 续学。文档、测试和部署配置都要迁移。
4. **回滚**：本稿文档 PR 直接 revert。实现阶段不双写；新增生词本表前必须登记、获批并做快照。已有学习数据只存在 v2 库，旧 Python 本来就跑不了 v2 库，所以回滚目标是上一个 Go 版本或快照，不是切回 v1 Python。
5. **验收**：旧表引用为 0；认证负例、5:3:2 分层抽样/确定性、评分降级、cursor 冲突、间隔／到期边界、训练导出等都有自动测试；满足下方“必须保持等价”和接口矩阵。

## 1. 背景与旧实现盘点

- **旧实现（2026-12-16 已删除）**：原 `services/srs-service/app` 下的 Python 过渡服务，入口 `app/main.py`，路由在 `app/api.py`，领域逻辑在 `app/domain`，数据访问在 `app/repo.py`。`docs/core/05-progress.md` 记录 187 条单测（其中 7 条真库），并明确是过渡，不是目标 Go 栈。[服务 README](../../../../../services/srs-service/README.md) 是介绍入口。
- **设计时表/代码不一致（旧代码已删除）**：原 `app/repo.py:37-39` 及后续查询 JOIN/读写的是 `user_books`、`book_words`、`learning_states`、`daily_draw_words`、`sessions`、`notebook_entries`；全服务没有 `user_words` 查询。v2 baseline 只有 `books`、`user_words`、`review_records`、`daily_draws` 四张学习核心表（`db/baseline/03-svc_srs.sql`）。
- **核心问题清单**：
  - 键还是 bigint 自增 ID，跨服务只保留整数；v2 要求对外只暴露 `w_…` / `b_…` / `u_…` 字符串 ID，内部外键为 `word_uid`/`user_id`。
  - 单词和“书–词”关系存在 srs 自己的 `book_words`；v2 的 `books.word_uids` 是唯一书单，词性和频段来自 word-service。
  - 每日抽词在 `daily_draw_words` 里逐词记状态，新词学习另用 `sessions`（`session_id`、`expires_at`）。v2 只留 `daily_draws(word_uids,cursor)` 和 `user_words`。
  - 当前书存在 `user_books.is_current`；v2 归 user-service 的 `current_book_uid`（旧列 `current_book_id` 已于 2026-12-16 直接切换时删除）。
  - 旧鉴权自己签 HS256，`exp` 可选；`SRS_INSECURE_DEV_AUTH` 的 `X-User-Id` 可绕过；`_check_internal` 仅在 `X-Internal-Token` 非空时校验；还存在 `SRS_FAKE_COMPUTE` 运行时后门。这些都不能带进新实现。
  - 旧“跳过”是改 `daily_draw_words.skip`；v2 是 `user_words.skipped_at`，不能把已学词退回未学。
- **旧实现处置**：设计合并后旧代码冻结，只修阻断联调的 bug；新 Go 代码另起入口，不新增旧表功能、不做 Python/Go 双写；切换完成后删除旧实现和对旧表的全部引用。双跑如需只做只读比对，不接用户写入。

## 2. 目标与非目标

**目标**

- 只读写 v2 的 `books`、`user_words`、`review_records`、`daily_draws`；生词本继续由 srs 提供时，只新增一张本服务自有的扩展表，不读别人库。
- 学习、抽词、评分、跳过、进度、连续天数、生词本、内部批量状态和训练导出全部由新 Go 服务承接。
- 所有用户路由走 auth-service 用户 token；所有内部路由走带 scope 的 service token；评分每次调用 train-service，失败降级但不本地算 FSRS。
- 接口以字符串 ID 为准，以 `docs/14` 的 `daily_draws.cursor` 模型为准；没有需要恢复的 v1 数据时提供清晰的一次性切换与回滚路径。

**非目标（本次不做）**

- 不做登录、注册、阅读、统计、训练页面；不改 train-service 的 FSRS 公式。
- 不实现动态词书生成（`books.kind='dynamic'` 的排期规则未定）；P0 只接受已种子化的 static 书。
- 不做旧 v1 学习历史的在线迁移或跨库直连；不把 v1 课程进度硬映射到 v2。
- 不引入 Redis、消息队列或新服务；不把学习数据同步到别的库。

## 3. 方案

### 3.1 目标技术栈与结构

- Go、chi、pgx、sqlc（按 [进度看板 §4.1](../../../../core/05-progress.md) 的 srs 技术栈行）；只用现有依赖，不引入 ORM。JWT/JWKS 可用标准库 `crypto/ed25519` 与现有 auth 契约实现，若需要用新库则单列审批。
- 目录提案：`cmd/srsd/main.go` 只做装配；`internal/config`、`internal/httpapi`（路由/鉴权中间件/DTO）、`internal/service`（用例、事务编排）、`internal/repo`（sqlc 查询）、`internal/domain`（draw/ordering/schedule/streak）、`internal/clients`（auth/users/words/train）分层。纯规则不碰 HTTP/DB，便于黄金用例。
- SQL 迁移仍走仓库的 `db/migrations` + `db/baseline` 流程，不在服务启动时自动迁库；sqlc 生成代码。所有服务间调用是 HTTP，禁止跨库 SQL/JOIN。
- 配置用环境变量注入，名称为建议：`SRS_DATABASE_URL`、`SRS_LISTEN_ADDR`、`SRS_AUTH_JWKS_URL`、`SRS_AUTH_ISSUER`、`SRS_AUTH_AUDIENCE`、`SRS_AUTH_BASE_URL`、`SRS_SERVICE_CLIENT_ID`、`SRS_SERVICE_CLIENT_SECRET`、`SRS_USER_SERVICE_URL`、`SRS_WORD_SERVICE_URL`、`SRS_TRAIN_SERVICE_URL`、`SRS_DEFAULT_TZ`。客户端密钥只从环境/密钥注入，不进仓库、日志或响应；默认时区建议 `Asia/Shanghai`，请求 `X-User-TZ` 优先。
- **鉴权复用 auth-service 现有契约**（已核对 [API.md](../../../../../services/auth-service/API.md)，并与 `internal/token/token.go`、`internal/httpapi/httpapi.go` 对照）：
  - 公钥取 `GET /auth/.well-known/jwks.json`（裸 JWKS，不套 data 信封），按 `Cache-Control: max-age=300` 缓存；遇未知 `kid` 刷新一次，公钥轮换期旧键保留。
  - 用户 token 校验 `alg=EdDSA`、`kid`、`iss=auth-service`、`aud=retain-the-word`、必填 `exp`/`iat`/`token_use=user`/`sub`/`uid`/`sid`；`sub` 必须能解析成正整数并作为 `user_id`，`uid` 仅作一致性校验，不能从请求体/请求头取用户身份。
  - 服务 token 同理验签并校验 `token_use=service` 与所需 scope。用户路由收到 service token、内部路由收到 user token、签名/iss/aud/alg/claims 不合法 → 401 `20001`；过期 → 401 `20002`；token_use 或 scope 不符 → 403 `30001`。`healthz/readyz` 不鉴权，但不返回敏感配置。
  - 出站：srs 用 `POST /auth/service-token` 的 client_id/client_secret 换 access token，内存缓存到过期前（留时钟偏移），401 刷新一次；令牌/密钥不落日志。建议给 srs 客户端分配 `users:settings:read`、`word:internal:read`、`train:compute`。它不需要别的服务入站用的 srs scope。
  - 入站 scope：`/srs/internal/states/*` 要 `srs:states:read`；`/srs/internal/reviews/export` 要 `srs:reviews:export`；新增内部生词本写入口要 `srs:notebook:write`。P0 本地验签，不逐请求 introspect；代价是登出/禁用后旧 access token 最长仍可用到 `exp`（现有 access 有效期为分钟级），如安全评审要求立即失效再加 introspection，需另配 `auth:introspect`。
- 彻底移除 `SRS_JWT_SECRET` 自签、`SRS_INSECURE_DEV_AUTH`/`X-User-Id`、可选 `X-Internal-Token` 和 `SRS_FAKE_COMPUTE`。按最新要求，测试不使用 mock/fake 客户端；跨服务验证连真实运行的服务，运行时后门更不得存在。

### 3.2 旧 → 新对照表

| 维度 | 旧实现 | 新实现（提案） | 备注 |
|---|---|---|---|
| 代码 | Python 过渡（已删除） | Go 入口 `cmd/srsd` + `internal/…` | 已切换并删旧实现；不再双写 |
| 表 | v1 六类学习/书/会话表 | `books`、`user_words`、`review_records`、`daily_draws` | 全部来自 v2 baseline；不重建 v1 表 |
| 生词本 | srs 自有 `notebook_entries`（v1 DDL 已不存在） | 同名的 srs 自有 v2 扩展表，`user_id` + `word_uid` + `source` + `added_at` + `removed_at` | 仅扩展表另走数据层审批；不跨库 FK |
| 键 | bigint 自增 id；阅读侧拼 `w_…` | 对外 `book_id`/`word_id` 是字符串 ID，库内 `word_uid` text、`user_id` bigint | 不再接受纯数字 ID |
| 书与进度 | join 写 `user_books`；逐词状态在 `learning_states` | 当前书只来自 user-service settings；学习行在 `user_words` | `books` 的 `word_uids` 是唯一书单；进度按已学/书总词数实时算 |
| 抽词 | 旧 `daily_draw_words` 每词状态 + 会话 | `daily_draws.word_uids[] + cursor`；候选 = 书词 − `user_words` 已有行 | 频段查 word-service；cursor 指向下一个未处理词 |
| 会话 | 服务端 `sessions` + session_id/expires_at | 无 session 表；新词用持久 cursor；复习每次查询“此刻到期” | 旧接口字段破坏性变化 |
| 评分 | 调 compute，带 fake/降级分支；旧状态表 | 每次调 train compute；降级不兜底；写 `review_records` 和 `user_words` | 失败仍按既有 D6/D13 语义，不本地算公式 |
| 认证 | 自签 HS256 + dev 旁路 + 弱内部 token | auth JWKS 本地验签，用户 token / service token 分轨 + scope | 旧头与旧 env 全部删除 |
| 配置/测试 | Python env、旧表 fixtures、fake-compute 开关 | 新 env、真库测试、真实服务联调；不使用 mock/fake | 测试迁移见 3.7 |

### 3.3 接口兼容矩阵

路径均带 srs 前缀 `/srs`。用户接口只收用户 token；内部接口只收 service token。下面是建议契约，合入本设计后由实现同步到 `docs/02` 并通知前端/read/trainer；除此之外不新增公开路由。

| 旧接口 | 新接口 | 请求/响应差异 | 是否破坏兼容 | 调用方/前端影响 |
|---|---|---|---|---|
| `GET /books` | 同路径 | `id` 为 `b_…`；每本 `joined`/`is_current` 改为从 user settings 计算，不再持久化加入关系 | 是（ID 形态） | 前端统一用字符串 ID；不再有多次加入历史 |
| `GET /books/{book_id}` | 同路径 | `book_id` 为 `b_…`；返回书 + 以 `user_words` 算的三层剩余数（键名建议 `band_remaining: {"1": n1, "2": n2, "3": n3}`） | 是（ID 形态） | 需 word-service 提供频段；动态书拒绝或标记暂不支持 |
| `POST /books/{book_id}/join` | 同路径 | 不再写 `user_books`，改用**该用户自己的 access token**调 user-service 设 `current_book_uid`；幂等设为当前书 | 内部行为变，路径保留 | user-service 的 v2 是前置；失败不返回假成功 |
| `GET /today` | 同路径 | 分组仍为 yesterday-failed / due / new；下一词从当前书和 `daily_draws.cursor` 来；所有 word/book ID 为字符串 | 是（字段来源/ID） | 今日新词只补 cursor 后的词；无行时可按既有抽词规则懒生成 |
| `POST /draw` | 同路径 | `book_id` 为当前/指定 `b_…`；`daily_draws` 按 （user_id, draw_date, book_uid） 幂等；响应给新词包与 cursor | 是（ID、抽样算法） | 同一天重复 draw 返回同一包，不重抽 |
| `GET /session/new?session_id=…` | `GET /session/new[?cursor=…]` | 删除 `session_id`/`expires_at`；用查询参数 cursor 作为客户端看到的游标，服务端只在等于已存 `daily_draws.cursor` 时继续返回 `word_uids[cursor:]` 对应卡片；响应带 `cursor,total,done` | 是（有意不兼容） | 前端不再保存服务端会话；cursor 不匹配 409，重新 GET 当前 cursor |
| `POST /session/new/submit`（session_id + word_id + self_eval） | 同路径 | 不再收 session_id；只允许 `word_uids[cursor]` 的单词且该词在 `user_words` 无行；成功后 cursor+1、写首条 `review_records`；响应带新 cursor/next_index/done | 是（请求/重复提交语义） | 重试可能 409；前端刷新游标，不能认为重复 POST 会再写一次 |
| `GET /session/review?session_id=…` | `GET /session/review` | 无会话/到期时间；每次读当前到期且 `fsrs_state IS NOT NULL` 的卡，按既有排序返回（建议上限仍为 500，总数单列） | 是（无断点会话） | 页面刷新重查当前到期；不需要 expires_at |
| `POST /session/review/submit`（session_id + word_id + rating + hint_level） | 同路径 | 不收 session_id；只接受已学、未跳过且已到期的词；提交评分后写 `user_words` + 追加一条 `review_records`；响应保留 `reviews[].rating_input`，剩余数单独给 | 是 | 旧前端去 session 字段；非到期/并发重复 409 |
| `POST /skip/{word_id}` | 同路径 | `word_id` 为字符串且必须等于当前 cursor 指向的新词；没有 `user_words` 行才插入 `skipped_at` 并前进 cursor；已学词不可跳 | 是（强制校验/ID） | 跳过不等复习；同日再读从 cursor 后继续 |
| `GET /state/{word_id}` | 同路径 | 无行或仅 skipped 也返回 200（建议 `mastery: "new"`，数值为 null，带 skipped_at），不再像旧实现的 40003；已学返回 `fsrs_state`、数值、last_review_at/next_review_at 等；增加 `review_count` | 是（冲突文档明确取新） | 前端不靠 404 判新词；master 仍只是展示派生标签 |
| `GET /notebook?source=…&page=…` | 同路径 | 只列 `removed_at IS NULL`；`word_id` 为字符串；分页沿用全局约定 | 是（ID 形态） | 依赖新扩展表获批 |
| `POST /notebook/add`（阅读侧曾直接用） | 用户路径仅用于用户自己的生词本；阅读改为新内部路径见下行 | 用户 token 的 `user_id` 只由 token 决定；body 只收 `word_id`/`source`；同词重加为恢复：清 `removed_at`、刷新 `added_at`/`source` | 是（调用方改组） | read-service 不再用用户头或服务 token 调用户接口 |
| `DELETE /notebook/{word_id}` | 同路径 | 软删 `removed_at`；幂等语义写清（已移除不再改时间）；响应兼容旧实际返回的 `{word_id,removed:true}` | 部分 | 同步 docs/02、09 当前矛盾；ID 字符串 |
| `GET /streak` | 同路径 | 只从 `review_records` 的 `reviewed_at` 算（新词首评现在也写该表，覆盖旧 `new_word_records` 的贡献）；响应口径保持一致 | 否（数值口径应为等价） | 注意时区仍按用户时区切日 |
| 无 | `POST /internal/notebook/add`（新） | 服务 token + scope `srs:notebook:write`；body `{user_id: number, word_id: string, source: "reading"}`；校验用户 ID 与词 ID 形态，不接收用户 token | 新增 | read-service 逐条改调此路径；部分成功语义仍由 read 负责 |
| `GET /internal/states/{user_id}`（实际旧/契约漂移） | 保留作兼容读，标 deprecated | 只读 `user_words`，输出 `word_id` 字符串，分页有界；内部调用优先批量；若后续 review 决定直接删，需要同一设计变更中通知 read | 是（ID） | 不能再用旧 GET 无界拉全量 |
| 实际存在 `POST /internal/states/batch`（docs/02 旧文档没写全） | 同路径，正式入契约 | 请求 `{user_id: number, word_ids: string[]}`，1..2000、去重保序；只返回存在的状态项，项内 `word_id` 为字符串、`last_result` 为 existing 的四种字符串；scope `srs:states:read` | 是（ID/鉴权） | read 一直调的是这个；补 docs/02 和 read 客户端去旧头 |
| `GET /internal/reviews/export` | 同路径 | 按 `reviewed_at` 闭区间/分页；`word_id` 字符串；旧八字段名不变，`interval_after` 来自新 `scheduled_days`；建议新增可选前后状态/难度/elapsed/model_kind/fsrs_version/degraded；只读 v2 `review_records` | 是（底层定义变化） | trainer 要按新增字段过滤降级与首评；白名单需 A 线/trainer 确认 |
| `GET /healthz`、`GET /readyz` | 同路径 | 无鉴权；就绪只探本库和必要配置，不回显连接串/密钥 | 否 | 部署探针沿用 |

补充接口规则：

- 对外请求字段仍沿用契约的 `word_id`/`book_id` 命名，只是值改字符串 UID；不再同时接受数字。
- 错误信封沿用现有统一响应与既有错误码；新增的“游标/状态冲突/非到期”归 409（建议沿用冲突码），参数错误 400，缺鉴权 401，scope/token_use 403，上游不可用为 5xx 且不暴露内部 URL/凭据。
- 会话字段是**有意的破坏性变化**：服务端不持久化复习会话，刷新看到的是最新到期集合；新词的学习进度由每日 draw 的 cursor 保存。前端要同步去 `session_id`/`expires_at`/`session/new?session_id`。
- 所有返回给外部的 ID 只能是字符串 ID；只有内部协议里已约定的数值 `user_id` 可保留数字，不再用字符串传数值/布尔。

### 3.4 行为等价与有意差异

| 行为 | 旧实现 | 新实现 | 是否等价 | 原因/影响 |
|---|---|---|---|---|
| 候选词 | `daily_draw_words` + 旧 book_words | `books.word_uids` 减去 `user_words` 已有行（已学、已跳过的都算有行） | 口径改为 v2 | 未处理词不建行、次日可重抽；跳过不算已学 |
| 频段 | srs 表里旧频段 | 只信 word-service；候选需批量拿 `freq_band`，srs 不算分位、不读词表库 | 否（数据源） | 频段缺失/上游不可用行为见下面 |
| 当日 draw | 旧逐词抽；以用户+日期做随机种子 | 建议种子含 `book_uid`（同日多书不串），用与语言无关的 SHA-256/HMAC 排序采样，Python 与 Go 不要求抽中同一组词；同日重放仍稳定 | 意为“稳定可重放”，不是词集相同 | 换语言无法承诺复刻旧 random 抽样；改算法要写进 ADR/黄金用例 |
| 5:3:2 与最大余数 | 旧抽样 | 保持：先按可用候选频段计数、最大余数分配名额、不补空档，不超过 `daily_new_words` | 是（必须） | 精确公式/边界沿用 docs/08 D 值，不靠四舍五入凑数 |
| 新词首评 | 写旧 `learning_states` + `new_word_records` | UPSERT `user_words`：`fsrs_state='learning'`、next=次日；追加 `review_records`（`state_before=NULL`、首评 `scheduled_days=0`）；cursor+1 | 语义等价，表/字段更换 | 一次事务提交；阶段/评分用 self_eval 映射 |
| 复习/首评的调度 | 调 train compute；间隔<1 与正常到期用 `domain/schedule`；降级 | 继续调用 compute，参数、超时（300ms）、重试（网络失败 1 次）及降级规则保持；降级不本地算 FSRS、不阻塞提交 | 是（必须） | train 是参数数据来源；降级样本不得进训练；新词中间状态仍须正确写记录 |
| 降级结果 | 失败也更新状态/给安全间隔，训练过滤 | 按既有 D6/D13：`interval_after=scheduled_days=interval_before`，next 按旧降级规则（约 now+24h）；不把降级伪装成成功模型结果 | 是（必须） | model_kind/version 的落库见“待确认”；训练排除此类记录 |
| 状态与计数 | `learning_states.mastery`、旧计数 | `user_words` 保留展示 mastery；建议状态转移：新词首评一律 learning；之后 learning+again→learning、review+again→relearning、relearning+again→relearning，hard/good/easy→review（relearning 除 again 外转 review）；首评 `review_count=1`，每次成功提交 +1；首次建立后的 again 才可能累加 lapse | 值是提案，需产品/train 确认 | 旧文档没定义完整转移；master 仍是缓存展示，不参与调度 |
| 跳过 | 改抽词临时表，不限制已学 | 只允许 cursor 当前词；仅无 `user_words` 行时插入 `skipped_at`，不会覆盖已学；推进 cursor 不写评分记录 | 更严格 | 已学不能通过 skip 清零；重复/越序 409 |
| 到期与今日分组 | yesterday-failed（`last_rating='again'` 且上次到期在今日零点前）、due、new；due 展示有上限并报告 deferred | 保持时分序逻辑、上限和时区切日；数据换成 `next_review_at`/`last_rating`/`fsrs_state` | 是（必须） | 文档/测试逐条回归旧 domain/ordering 的边界 |
| 学习进度 | `learning_states` 计数 | 已学 = `fsrs_state IS NOT NULL AND skipped_at IS NULL`；总数 = `cardinality(book.word_uids)`；达到 98% 显示完成，跳过不算已学 | 口径按 v2 | 进度读时计算，不存冗余完成表 |
| 连续天数 | review_records + new_word_records 的日期并集 | 只读统一后的 review_records（首评也在内） | 是（必须） | 时区按 `X-User-TZ`，缺省/非法回退见旧 tzctx |
| 导出 | 旧记录表；首词可能不入导出 | 建议统一从 review_records 导出，`interval_before` 对应 `interval_before`，`interval_after` 对应 `scheduled_days`，`reviewed_at` 对应 `reviewed_at`，附加前后状态、difficulty、elapsed、model_kind、fsrs_version 等纯学习字段；不得带画像 | 数据源变化 | 训练方要能剔除首评/降级；白名单变更需 07/A 线确认 |
| 正常成功的含义 | fake_compute 可绕开 train | 运行时只允许真实 train；失败按降级；测试也连真实服务，不设 fake/mock 分支 | 有意去掉后门 | 不再有可配置的假学习结果 |

**必须保持等价的行为**（验收依据）：

- 5:3:2、候选频段计数、最大余数、名额不超过 `daily_new_words`、不足不硬凑；同用户同日同书重复 draw 幂等。
- 同一输入的确定性抽样可重放；不同用户/日期/书互相隔离；不因 map 遍历顺序改变结果。
- 所有未到期词不进 due；`last_rating='again'` 的昨日失败优先；每日新词不超过设置；时区边界按用户本地日期；连续天数跨时区不重复计。
- 新词首评必调 compute（除非网络/上游失败进入降级）；成功与降级都不重复扣减 cursor；已学词不能被 skip 清掉。
- 无论 compute 成功/降级，用户可见且必须写入的边界值都不丢：`state_before`、评分原始输入与生效档位、时间、前后数值、模型种类、版本或未知时的 NULL。不能用 0 冒充未知，不把参数版本字符串乱塞 smallint。
- 所有旧 v1 表不读不写；跨服务只走 HTTP；失败不留半条记录。

**建议的两个确定性实现细节（待评审）**：

- `next review`、是否次日等时间运算沿用旧 `schedule` 的本地日历边界，不改成 UTC 固定 24 小时；降级仍按旧规定，不能悄悄改成同一规则。
- `fsrs_version` 先不硬映射：train-service 的 `params_version` 是 `v1` 或 `u<id>` 字符串，与 v2 的 smallint 不能安全转换；P0 建议写 NULL，直到 train 给数值版本。不要用解析到的用户号冒充版本。

### 3.5 数据读写矩阵

“外部设置”指通过 user-service HTTP；“词频”指经 word-service HTTP。srs 不直接读 `svc_user`/`svc_word`。外部 HTTP 不在本地事务内。

| 接口/用例 | 读表/列 | 写表/列 | 事务边界 | 表归属服务 |
|---|---|---|---|---|
| `GET /books` | `books(id,title,kind,…)`、`user_words(user_id,word_uid,fsrs_state,skipped_at)`；外部设置（当前书） | 无 | 只读 | srs |
| `GET /books/{book_id}` | `books.word_uids`、`user_words`（按书计算已学/余量）；外部词频 | 无 | 只读；外部调用在事务外 | srs + word 外部 |
| `POST /books/{book_id}/join` | 校验 `books.id`；调用 settings 前读当前设置 | 无 srs 表写入；user-service 写 `current_book_uid` | 不自开本地写事务；转发用户 token；超时按外部错误 | srs 校验 + user 存储 |
| `GET /today` | `books.word_uids`、`user_words(next_review_at,last_rating,fsrs_state,skipped_at,…)`、`daily_draws(word_uids,cursor)`；settings 的时区/新词数；可能词频 | 若当日尚无 draw，按 draw 路径幂等创建 `daily_draws` | 抽词写入独立短事务；读取当前状态在一致快照内 | srs |
| `POST /draw` | `books.kind,word_uids`、`user_words` 已有行、`daily_draws`；settings 新词数；外部词频 | `daily_draws(user_id,draw_date,book_uid,word_uids,created_at)`，唯一键冲突则读回既有 | 外部频段取完且决定词集后，单事务 INSERT … ON CONFLICT；并发只有一个新建；不改 user_words | srs |
| `GET /session/new` | `daily_draws.cursor,word_uids`；`user_words` 判未处理；必要时懒确保当日 draw | 只有懒生成时可写 `daily_draws`；正常仅 cursor 前进由提交做 | 只读；cursor 校验与提交共用事务规则 | srs |
| `POST /session/new/submit` | `daily_draws` 当前 cursor 的词、`books.word_uids`；`user_words` 无行；调 compute | 事务内 INSERT/UPDATE `user_words`（新行、learning、next、计数、last_rating…）、INSERT `review_records`（before NULL）、UPDATE `daily_draws.cursor=cursor+1` | 先做只读校验和 compute（不在 DB 事务持锁）；提交事务重读 cursor/行仍匹配才写，全成/全不成；并发只有一个成功，另一个 409 | srs |
| `POST /session/review/submit` | `user_words`（FOR UPDATE 或等价 CAS 的快照；已学、未跳、到期）；调 compute | 更新 `user_words` 的稳定性/难度/状态/next/last_rating/last_review_at/计数；INSERT `review_records` 全 before/after/elapsed/scheduled_days | compute 后短事务重新检查到期和版本，再写两表；不存在半条 review；重复/并发不二次写 | srs |
| `POST /skip/{word_id}` | `daily_draws` 当前 cursor 指词；`user_words` 是否有行 | 仅无行时插入 `user_words`（`user_id`、`word_uid`、`book_uid`、`skipped_at`；学习状态及数值为 NULL），并 UPDATE `daily_draws.cursor+1` | 单事务；条件更新 cursor 防并发双跳；已学/不在当前词 409 | srs |
| `GET /state/{word_id}` | `user_words` 中该用户该词 | 无 | 只读 | srs |
| `GET /streak` | `review_records.reviewed_at`（用户全部或按旧有限窗口），按用户时区切日；首评现已入此表 | 无 | 只读 | srs |
| `GET /notebook`、用户 `POST /notebook/add`、`DELETE /notebook/{word_id}` | `notebook_entries(user_id,word_uid,source,removed_at…)` | 用户 token 推 user_id；add 插入或恢复（清 removed_at、刷新时间/source），delete 置 `removed_at` | 每请求短事务；用户只能读写自己的行 | srs 扩表（待批准） |
| `POST /internal/notebook/add` | 取服务 token 的调用者 scope；body 的 `user_id` 经过范围校验；可选确认词存在于 word-service | 同上插入/恢复生词本，不创建 `user_words` 学习行 | 单条短事务；read 批量部分成功由 read 统计 | srs 扩表 + word 外部 |
| `POST /internal/states/batch`＋旧 GET states | `user_words` 按 `user_id,word_uid IN(…)`；`last_result,fsrs_state,next_review_at…` | 无 | 只读；保序去重 | srs |
| `GET /internal/reviews/export` | `review_records` 按 user_id、reviewed_at 范围、页码 | 无 | 只读；稳定排序 `(reviewed_at,id)` | srs |
| 评分/抽词需要的出站 | 不读本地别的表；`train /fsrs/compute`、`word /internal/batch`、`users /internal/settings/…`、`auth /jwks` | 无 | HTTP，超时/取消随请求；compute 失败进入既有降级；频段/设置失败不编造成功 | 各上游服务 |

数据不变量与事务细则：

- `daily_draws`：`0 ≤ cursor ≤ cardinality(word_uids)`；cursor 是“下一个未处理”的下标；只前移，不倒退。已处理词不因次日重抽回 cursor。重放 draw 返回旧快照，即使随后有人已学词，也不重算今日包。
- `user_words`：正常学习行有 `fsrs_state` 和下一复习时间；跳过行 `skipped_at IS NOT NULL` 且没有学习数值；已学者不得写跳过。复习只在已学行上做。不存在新词专用第二张记录表。
- `review_records` 追加写，无 UPDATE/DELETE 应用路径；首次记录 `state_before IS NULL`、`state_after='learning'`、`scheduled_days=0`；降级记录按 D13 与成功可区分（新字段/等价的显式标记需与 train 确认，不能靠误读 0）。
- 写入 `user_words` 与同次 `review_records` 必须在同一事务，cursor 与首评也在同一事务。compute 在事务外，事务内重新验证快照/cursor，防止并发提交双写；冲突返回 409，不静默覆盖。
- 词频取不到或频段缺失：不把未知硬塞成真实频段静默扭曲 5:3:2；建议词表服务故障直接返回依赖不可用（不发错误新词包），缺项/无频段按旧 D1 的落档并告警，具体见待确认。词频可按 UID 短缓存，但同一响应内必须是一致版本。
- 分批调 word-service 的既有上限是每次 100；不擅自假设更大上限。候选集合按 UID 分组取回频段，srs 只保存/计算本次抽词需要的临时计数，不复制 word-service 的词表主数据表。
- `scheduled_days` 是成功 compute 返回的下次间隔；首评固定 0；降级用 interval_before 的值以保 D13 训练过滤。展示用 `next_review_at` 仍按各自时间规则计算。`fsrs_version` 无数值版本时 NULL，而不是 0。

### 3.6 数据迁移与切换

- **现状与执行前检查**：v2 数据库已按 baseline 建好 4 表并 seed 8 本；目前没有 v1→v2 的 srs 用户学习数据回填逻辑。切换前由部署者查一遍四表行数（尤其 `user_words`、`review_records`、`daily_draws`）和 sequence/约束，记录到变更记录。如果发现需要保留的真实旧用户数据，**停止自动切换，另立 ETL 设计**；不在本设计里猜映射，也不跨库 SQL/JOIN。
- **允许的新增**：只有生词本扩展表（建议名 `notebook_entries`，服务自有，无跨库外键）。按 AGENTS §2 先登记 [进度看板 §3](../../../../core/05-progress.md)、取得数据层负责人明确同意，再在同一实现 PR 写 `db/migrations/YYYYMMDDHHMM__srs__…sql` 并同步 `db/baseline/03-svc_srs.sql`。推荐一行一对 （user_id, word_uid），软删 `removed_at`，重加恢复；具体索引/约束在 migration 评审定。**本 PR 不创建表**。
- **前置依赖（都落地后才可切换）**：
  1. auth-service 资源服务接入 + srs 服务客户端凭证/scope（用户 token、service token、入站 scope）。
  2. user-service 能读/写 `current_book_uid`（已于 2026-12-16 实现并直接切换，旧列已删除），并通过用户 token 接受 `/users/me/settings`；srs 内部读设置的路径按当前完整前缀 `/users/internal/settings/{user_id}` 对齐，不能直读其库。
  3. word-service 内部批量接口返回频段（及可选 rank）；在它落地前新词 draw 不能宣称完成。read-service 改调新的内部生词本入口并去掉旧头/用户模拟。
  4. train-service 的管理/服务鉴权已可用，compute 契约与数值版本是否提供确定。
- **切换步骤（2026-12-16 已部署）**：设计时的前置要求是 word/train 就绪且迁移审批完成；owner 当日要求先部署已合并的 user/srs v2 做真实链路，因此实际顺序为：真库/真 auth 测试 → 部署 Go `srsd` 并启动 systemd `srs-service.service`（回环 8003）→ 网关把 `/srs/*` 指向新服务 → 经网关跑真实 auth token 选书/设置回读 smoke → 删除旧 Python。只有 Go 是写者，**不双写、不双读用户请求**。后续 word-service / train-service 已上线，主链路真实验收入 [docs/05 §1.9](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#19-wordreadtrain-上线与四服务真实链路验收2026-12-16)（除生词本 501 外通过）；生词本扩展表未获批未建。回滚窗口内保留上一 Go 版本或备份，不接受旧 Python 再写 v2。
- **旧表/旧列**：v2 基线已不含 v1 六类表；新代码不得重建或引用。实现 PR 要删旧 repo/SQL 与 fixtures 中的旧表引用；旧 Python 实现已于 2026-12-16 部署切换后删除；旧会话的兼容层不保留“兼容 v1 表”的分支。旧 `current_book_id` 已由 user-service 直接切换的 migration 删除（2026-12-16），不归 srs。
- **回滚**：见下节。任何数据快照/导出不得提交到仓库；执行环境凭据不写进文档/日志。

### 3.7 测试迁移

设计时旧测试位于 `services/srs-service/tests`（已随旧 Python 删除）：`test_draw.py`、`test_ordering.py`、`test_mapping.py`、`test_schedule.py`、`test_streak.py`、`test_clients.py`、`test_fake_compute.py`、`test_api.py`、`test_integration_pg.py`（另有 `conftest.py`、`fakes.py` 两个测试基础设施文件）。方案是保留用例语义，不照搬旧表 fixture 或 monkeypatch。按最新实现要求，测试不做 mock/fake 替身：只对无外部依赖的纯函数写单元测试；跨服务/接口验证使用真实运行的服务。

| 旧测试/用例 | 新测试位置（建议） | 覆盖点 | 状态 |
|---|---|---|---|
| `test_draw.py` | `internal/domain/draw_test.go` + HTTP 测试 | 5:3:2、最大余数、名额上限、无候选、频段缺失、同种子稳定、不同书/日期隔离 | 待迁移，golden 需按新 v2 seed 重算，旧随机词集不要求一致 |
| `test_ordering.py` | `internal/domain/ordering_test.go` | again 昨日失败优先、due、今日新、deferred、到期边界、稳定排序 | 待迁移 |
| `test_mapping.py` | `internal/domain/state_test.go` | self_eval→rating、hint 降档、状态转移、首评/new→learning、mastery 派生 | 待迁移并补上面状态表确认后的用例 |
| `test_schedule.py` | `internal/domain/schedule_test.go` | 本地日界/DST、次评时刻、间隔<1、降级 next | 待迁移 |
| `test_streak.py` | `internal/domain/streak_test.go` | 时区跨日、连续/断签、首评计入、今日结算 | 待迁移；改用统一 review_records 输入 |
| `test_clients.py` | 真实服务联调 + `internal/clients/*_test.go`（仅纯逻辑） | Authorization 必带、token_use/scope/过期/换钥、出站 service token、compute 成功与降级、word 频段 | 重写；连真实 auth/word/train 服务，不用 fake JWKS/mock；旧 X-Internal-Token/X-Service 用例删除 |
| `test_fake_compute.py` | 删除 fake 测试，仅保留真实 train/API 联调用例 | 成功/降级响应来自真实 train；运行时 fake 后门不存在 | 不迁移 mock/fake 测试 |
| `test_api.py` | `internal/httpapi` 路由测试 | 全接口契约（字符串 ID、cursor、409、无 session 字段、用户隔离、错误信封、notebook 软删恢复） | 待迁移，新增负例见下 |
| `test_integration_pg.py` | `internal/repo` + 集成目录，对临时库回放 baseline | 真实约束、事务原子性、cursor 前移、review 追加、并发 draw/submit、无旧表引用 | 待迁移；每次从 baseline + approved migration 建临时库，跑后核对表数 |

必须新增：auth 负例（缺/错 alg、kid、iss、aud、exp、token_use、scope、无 exp、service token 冒充 user）、游标越序/重复 POST/并发提交（只写一次）、跳过不能抹掉已学、无行/仅跳过 state 返回、三层余量、book 切换跨服务失败、export 分页/闭区间/降级筛选、notebook 重加软删和用户隔离、版本 NULL 的真实语义、取消/超时的原子性；并保留共享 FSRS 金用例由 train-service 统一负责，srs 只断言“每次调用 + 正确传参/记录返回值”，不在 srs 复制公式。

### 3.8 文档同步清单

以下为**实现 PR**需同步的项；本设计 PR 只新增本稿，不改公共文档：

- [ ] [docs/core/01-architecture.md](../../../../core/01-architecture.md)：如有服务边界/表归属的新表述，以一句话指向本稿。
- [ ] [docs/core/02-api-contract.md](../../../../core/02-api-contract.md)：补上实际存在的 `internal/states/batch`、新 `internal/notebook/add`、session 去留、字符串 ID、auth scope、状态新词返回、export 字段与 v2 周期（交汇契约需双方确认）。
- [ ] [docs/core/03-db-schema.md](../../../../core/03-db-schema.md)：扩表（若获批）及 review/auth 相关约束同步；与 v2 baseline 的旧冲突应注明以专门文档/基线为准。
- [ ] [docs/core/04-dev-handbook.md](../../../../core/04-dev-handbook.md)：联调顺序/env 配置/本地起服务方式（如涉及）。
- [ ] [docs/core/05-progress.md](../../../../core/05-progress.md)：srs 行、B-10/B-11/B-12 证据、设计/实现状态与阻塞关闭。
- [ ] [docs/core/07-fsrs-architecture.md](../../../../core/07-fsrs-architecture.md)：export 白名单/降级过滤/版本字段交界（trainer/A 线确认）。
- [ ] [docs/08-srs-决策与接口增补.md](../../../08-srs-决策与接口增补.md)、[docs/core/09-前端接口冻结清单.md](../../../../core/09-前端接口冻结清单.md)、[docs/14-数据库设计v2.md](../../../14-数据库设计v2.md)：标注 v1 旧字段/会话已被 v2 取代，保留决策历史，不静默改结论；待确认项有结论后再更新。
- [ ] [docs/15-v2-跨库改造.md](../../../15-v2-跨库改造.md)：`current_book_uid`、read-service 调用路径/scope 的落地状态。
- [ ] [docs/core/02-api-contract.md](../../../../core/02-api-contract.md) 的 OpenAPI/接口文档与 [服务 README](../../../../../services/srs-service/README.md)、根 [README](../../../../../README.md)、[db/README](../../../../../db/README.md) 如有受影响一并更新。
- [ ] auth-service/word-service/read-service 各服务 README/API 文档和配置样例（只写变量名，不写密钥）。

## 4. 影响面

| 维度 | 影响 |
|---|---|
| 表 / 列 | 只依赖 v2 四表；建议新增 srs 自有 `notebook_entries`（必须先获批+基线/migration；没有授权不做 DDL）。不保留 sessions/user_books/book_words/learning_states/daily_draw_words 等旧表 |
| 接口 | srs 公共 ID、session、draw、state、notebook 路径/字段按 §3.3 变；新增内部生词本入口，正式登记内部批量状态；export 增加字段需 trainer 同意 |
| 服务 | user-service 前置（current_book_uid + settings HTTP）；word-service 前置（freq_band）；read-service 改内部调；train-service 版本/导出契约；auth-service 配 srs client、scope、JWKS；部署与网关改指 Go |
| 已存数据 | v2 库目前无旧学习数据迁移（执行前复核）；已有新数据不回填、不覆盖；新增表从空开始；旧 Python 已删除，不可作为回滚写者 |
| 文档 | §3.8 全部；进度看板 B-10/B-11/B-12 关闭证据 |
| 依赖 / 配置 | 保留 Go/chi/pgx/sqlc；移除自签/旁路/fake env；新增 JWKS/issuer/aud/service client secret 等 env；服务账户/scope 运维配置 |
| 部署 | 2026-12-16 已部署 B 机 systemd `srs-service.service`：回环 `127.0.0.1:8003`，网关 `/srs/*`，内部路径网关 403/30001；只保留 Go 一个写入者。word/train 后续已上线；当时全链路验收除生词本 501 之外通过（[docs/05 §1.9](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#19-wordreadtrain-上线与四服务真实链路验收2026-12-16)）；生词本现已按独立设计实现并经真实网关验收 69/69（[docs/05 §1.13](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#113-srs-service-生词本实现上线与真实数据验收2026-12-16)） |

## 5. 回滚方式

- **本设计 PR**：纯文档，直接 revert 本提交即可，无数据/代码回滚。
- **实现前快照（必须）**：由部署者在变更窗口前对 `svc_srs` 做可恢复备份，例如 `pg_dump --format=custom --file=.local/backups/<UTC时间>-svc_srs.dump`（或环境现有等价备份流程），核对退出码和校验和；路径仅示意放在 gitignored 的 `.local/backups/`，不提交，不记录凭据。用备份恢复到临时库回放 baseline+migration，通过才切流。
- **生词本扩展表**：优先是切换前不建/不给它写流量；上线后回滚应用版本并停用生词本路由，已写入行不直接删。若必须撤 DDL，只能在停写、确认没有需要保留的数据且取得数据层同意后按 migration 评审过的回滚脚本执行，并保留快照；不要以“回滚”为由在共享库直接 DROP。实现 migration PR 应随附的回滚 SQL 草案（未执行，仅文档）：

```sql
-- 只在已停写且该表无保留数据/已导出快照时执行；有数据则恢复快照
DROP TABLE IF EXISTS notebook_entries;
```

  这条 SQL 只撤新增扩展表，**不动** v2 baseline 的四张表、不删学习数据。若已有应保留数据，不执行 DROP，改走快照恢复并导出白名单字段。
- **代码/配置**：回滚到切换前最后一个 Go 镜像/提交及其环境配置（旧版本仍需同一个 v2 库）；重新分配网关指向。旧 Python 已于 2026-12-16 删除，不能作为运行时回退，必要时只能把整个 `svc_srs` 快照恢复到单独临时库调查。回滚后先做只读校验，不重放已写 `review_records`。
- **已有新数据**：不回填 v1，不伪造 v1 记录；`review_records` 追加写、不 UPDATE/DELETE。若需导出，只导白名单学习字段，经 train/A 线同意；恢复快照会丢失切换后的学习写入，必须由负责人明确接受这一数据丢失窗口。

## 6. 验收标准

| 检查项 | 标准 | 怎么验 |
|---|---|---|
| 本设计 PR | 只新增/改文档，无代码、SQL、migration、seed、部署脚本；链接可达；契约冲突以“待确认”列出不私自改 | git diff、相对链接检查、人评审 |
| 行为等价 | §3.4 的必须保持项逐条通过：5:3:2/余数/限额、确定性与隔离、到期优先、时区/连续天、降级与 cursor 原子性 | 无外部依赖的纯函数单测 + 真实服务集成 + 真库测试；不使用 mock/fake 客户端；黄金表逐项映射 |
| 认证与权限 | 无旧自签、`X-User-Id`/`X-Internal-Token`、fake-compute 路径；用户/服务 token、scope、过期、换 key 正反例全过；用户只能改自己数据 | 连真实 auth 的 JWKS/签票做验签与权限 smoke；全仓 grep 旧 env/头 |
| 接口契约 | 与 §3.3、经确认的 docs/02 一致；字符串 ID 无数字外泄；session 旧字段不返回；409 冲突不写半条；export 字段白名单通过 train 审核 | 契约测试；响应 JSON schema/字段核对；兼容性评审 |
| 数据与迁移 | 建临时空库 → baseline 4 表 → 获批 extension migration（若通过）→ 表数/约束/序列核对；新服务只引用 v2 表，旧表引用为 0；并发下每个评分只有一条 review | SQL 查询 `information_schema`/约束、grep、并发集成测试；执行前四表行数记录 |
| 性能/超时 | compute 每次总预算≤既有 300ms×允许重试；不把 compute 放 DB 长事务；读接口与抽词有可测 P95 基线（建议读≤300ms、写含上游≤500ms，评审确认后纳入 SLO） | benchmark/负载 smoke；缓存与上游超时统计；不达标记录成阻塞而非虚报 |
| 旧实现清理 | 切换验收后 Python 旧实现、旧 repo/SQL/fixtures、旧会话兼容分支不再被新入口引用；旧表依赖为 0 | diff、grep、码评审；§3.8 勾完 |
| 文档同步 | §3.8 全部完成；docs/02、07 交汇已双方确认；旧冲突标注清楚 | 相对链接检查 + review 记录 |
| 敏感信息 | 仓库、日志、PR 不含口令、密钥、公网 IP/主机名；导出只含白名单 | 推送后再扫、日志抽样/secret scan |

## 7. 待确认项

| 编号 | 问题 | 建议 | 负责人/结论 |
|---|---|---|---|
| Q1 | word-service 的 internal batch 尚未返回 `freq_band`，不够做 5:3:2 | 建议在该既有接口 items 加 `freq_band`（和可选 `freq_rank`），每次仍按现有 100 上限分批；srs 不在本地按频率算分位。上游不可用返回依赖错误，不悄悄发错误包 | word-service/B 线确认，未定 |
| Q2 | user-service 的 `current_book_uid` 与 settings v2 已落地（2026-12-16）；当前书的读写是否统一为：写时转发用户 token 调 `PUT /users/me/settings`，内部读用 service token 调 `/users/internal/settings/{user_id}`？ | join 只转发用户自己的 token 设 `current_book_uid`，内部读 `/users/internal/settings/{user_id}`；不读 `svc_user`。prefix 以现有 /users 完整路径和 docs/02 前缀约定为准，契约/返回冲突一并修 | user-service/A 线+契约 owner，未定 |
| Q3 | 生词本是否继续由 srs 提供；如继续需新表 | 建议按 docs/14 §9 建 srs 自有 `notebook_entries`：一对 （user_id, word_uid），source 受限、added_at/removed_at 软删恢复，无跨库 FK。先登记 §3、数据层人明确同意、同 PR migration+baseline，未批不做 DDL | srs + 数据层负责人，未定 |
| Q4 | 旧会话接口是否接受破坏式改 cursor/无 session_id/expires_at；read 改新内部生词本路径 | 建议接受：新词用 persistent cursor，复习取当前到期；新路径 `POST /srs/internal/notebook/add` + `srs:notebook:write`；read 删除旧头/用户 token 模拟。更新前端、read、docs02/09 | 产品/前端 + read/A 线，未定 |
| Q5 | `fsrs_state` 转移、`review_count/lapse` 的精确口径；`fsrs_version` smallint 无法映射 train 的字符串 parameter version | 建议用 §3.4 状态提案，首评 count=1、之后每次完成 +1（lapse 仅学习建立后的 again 计），提交测试锁定；无 train 数值版本时 fsrs_version=NULL，不猜测/不强填 0；需要版本可追溯则让 train 提供数值版本 | 产品 + train/A 线，未定 |
| Q6 | export 白名单是否扩展、是否包含新词首评，以及训练如何过滤降级 | 建议统一导出 review_records，保留八字段并追加纯学习字段（state_before/after、difficulty、elapsed、model_kind/version、degraded 显式标记建议）；降级不进训练，首评按训练契约清晰标识；不含画像。必须 train/A 双方确认后再写 docs/02、07 | train/A 线 + trainer，未定 |
| Q7 | 认证切换和 scope 授予/凭据分配是否由 auth 运维就绪，P0 不做逐请求 introspect 的登出窗口是否接受 | 建议 srs 服务 client 给 `users:settings:read`、`word:internal:read`、`train:compute`；入站按 §3.1 scope；本地验签 P0，登出/禁用延迟至 access exp（≤现有有效期），如需即时另加 introspect 需求 | auth 运维 + 安全评审，未定 |
| Q8 | 确定性抽样 exact seed/算法、降级精确 next、频段缺失兜底、状态无行返回是提案还是已定产品行为 | 建议 seed 含 user/book/date，用 SHA-256/HMAC 排序而非复刻 Python random；保留时间/降级/统计语义，明确 golden 重算；无行/仅跳 state 200 new，缺频段告警落档，词表不可用直接依赖错。开会确认后写入 docs/08、09/14 | 产品 + srs owner，未定 |
| Q9 | P0 是否只接 static 书；动态书何时排 | 建议先 static，dynamic 返回未支持而不是造规则；先补动态书算法设计再做 | 产品/架构 owner，未定 |
| Q10 | 旧 `docs/02` 的 GET states 与真实 read batch、`docs/14` DDL 附录与 baseline 等文档漂移 | 建议以 v2 baseline + 本稿核实结果为准，实现时同步 `docs/02`、`07`、`09`、`14`、`15` 并标注旧内容已废；交叉契约需双方确认，不能拿旧文档当实现要求 | lead 整理、相关 owner 评审，未定 |

---

## 提 PR 时的自查

- [x] 只改文档，没有代码 / SQL / migration / seed / 部署脚本（SQL 只作为回滚设计示意，不作为 migration 添加）
- [x] 元信息、RFC 摘要、一至七节与必须的矩阵都填了，回滚不空
- [x] 旧→新映射、接口兼容、行为差异、测试迁移、数据读写矩阵都写了
- [x] 影响面列了 word/user/auth/train/read 与文档
- [x] 相对链接已检查
- [x] 无口令、密钥、公网 IP、主机名
- [x] 新决策/待确认项已单列，不把口头结论或设计提案当定论
