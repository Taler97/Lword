# srs-service

间隔复习服务。v2 实现为 Go（chi + pgx），只访问本服务的 `books` / `user_words` / `review_records` / `notebook_entries` 与 `study_plans` / `study_plan_items` / `study_attempts`，并向 user / word / train-service 发 HTTP 请求。设计依据：[srs-service v2 重写设计稿](../../docs/historyDesign/services/srs-service/design/srs-service-v2重写设计稿.md)（[PR #57](https://github.com/Taler97/retain-the-word/pull/57) 已合并）；当前学习流程按 [docs/design/26 统一学习流程设计稿 v3](../../docs/design/26-统一学习流程设计稿.md)（PR #91 已合并），旧的 [docs/historyDesign/22 v2 落地](../../docs/historyDesign/22-v2学习流程-后端落地设计稿.md) 与 [docs/historyDesign/25 秒了](../../docs/historyDesign/25-秒了-设计稿.md) 只作历史记录。调用方接口见 [API.md](API.md)。

> 状态：v2 Go 已通过 [PR #58](https://github.com/Taler97/retain-the-word/pull/58) 合并，并在 B 机部署（2026-12-16，systemd `srs-service.service`，`/opt/srs-service/srsd`，回环 `127.0.0.1:8003`，网关 `/srs/*`）。旧 Python 实现已删除；`cmd/`、`internal/` 是唯一实现。已按 [docs/design/26 v3](../../docs/design/26-统一学习流程设计稿.md) 实现统一学习流程（三选一、answer→detail→next、秒了名单、compute-batch 按批结算、午夜 sweeper），PR #92 已合并（47b0233）并于 2026-12-19 在 B 机上线（见 [docs/core/05 §1.24](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#124-统一学习流程-v3-上线与验收2026-12-19已部署)）；线上为 v3 的 `study/answer`、`study/next` 与 GET `quick-known`（旧 `learn-complete`/`grade`/旧 `quick-known` POST 已退役）。当前契约以 [docs/core/02 §4–5](../../docs/core/02-api-contract.md) 与 [API.md](API.md) 为准。新用户词汇清单（[docs/design/30 设计稿](../../docs/design/30-新用户词汇清单测试设计稿.md)）的设计 PR #111 已合并；后端实现 PR #120 已合并（2026-12-25），尚未部署，功能开关 `SRS_WORD_CHECKLIST_ENABLED` 默认关闭；上线需先应用迁移、配置开关并重新构建。此前 v2 的真实验收与生词本 69/69 见 [docs/core/05 §1.19](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#119-pr-74--75--76-上线与验收2026-12-18已部署)、[§1.13](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#113-srs-service-生词本实现上线与真实数据验收2026-12-16)（历史快照）；生词本自动成为后续新建计划的新词优先候选（[docs/31](../../docs/design/31-生词本接入学习闭环设计稿.md)）的后端实现 PR #122 已合并（2026-12-25），尚未部署；部署后收藏会自动成为候选，写入仍不创建学习记录、不写 FSRS 字段，也不保证次日复习。

## 结构

| 路径 | 职责 |
|---|---|
| `cmd/srsd/main.go` | 唯一入口：配置、连接池、HTTP server、优雅退出 |
| `internal/config` | 环境变量配置，启动时校验必填项 |
| `internal/httpapi` | 路由、用户/服务鉴权、统一信封与错误映射 |
| `internal/service` | 词书、today 只读、固定计划建/恢复、三选一 answer、详情 next、批次结算（最后 answer 同事务 + 午夜 sweeper/enter 兜底）、GET 秒杀名单与逐词恢复、新用户词汇清单（GET/complete/skip）、状态、连续天数、内部读写 |
| `internal/domain` | 纯规则：waiting_answer→showing_detail→done 状态机、按 choice+elapsed_ms 的评分映射（2s/5s/10s 边界）、确定性抽词、时间边界、连续天数；有单测 |
| `internal/repo` | 只用 `pgx` 访问 `books` / `user_words` / `review_records` / `notebook_entries` / `study_plans` / `study_plan_items` / `study_attempts` / `vocab_checklist_states`；`daily_draws` 仅保留历史数据 |
| `internal/clients` | user / word / train 的真实 HTTP 适配器 |
| `internal/auth` | auth-service JWKS 本地验签（EdDSA）、service token 客户端缓存 |

旧 Python 的 `app/`、`tests/`、`pyproject.toml` 对应 v1 的旧表，不能连当前 v2 库，已随 v2 切换删除；当前 Go 是唯一实现。

## 运行

必填：

| 变量 | 说明 |
|---|---|
| `SRS_DATABASE_URL` | `svc_srs` 的 PostgreSQL DSN |
| `SRS_AUTH_BASE_URL` | auth-service 根地址，也用于 `/auth/service-token` |
| `SRS_AUTH_JWKS_URL` | 可省；默认 `{SRS_AUTH_BASE_URL}/auth/.well-known/jwks.json` |
| `SRS_SERVICE_CLIENT_ID` / `SRS_SERVICE_CLIENT_SECRET` | auth-service 分配给 srs 的 service client |

常用可选变量：`SRS_LISTEN_ADDR`（默认 `:8003`）、`SRS_AUTH_ISSUER`（`auth-service`）、`SRS_AUTH_AUDIENCE`（`retain-the-word`）、`SRS_USER_SERVICE_URL`（默认 `http://127.0.0.1:8002`）、`SRS_WORD_SERVICE_URL`（默认 `http://127.0.0.1:3002`）、`SRS_TRAIN_SERVICE_URL`（默认 `http://127.0.0.1:8005`）、`SRS_TRAIN_TIMEOUT_MS`（300）、`SRS_TRAIN_RETRIES`（1）、`SRS_DEFAULT_TZ`（`Asia/Shanghai`）、`SRS_DEFAULT_DAILY_REMEMBER_LIMIT`（20，每轮任务上限 N：计划项上限，不是已记住数）、`SRS_DEFAULT_HINT_ENABLED`（`true`）、`SRS_DEFAULT_MODEL_KIND`（`universal`）、`SRS_BOOK_SWITCH_RESET_ENABLED`（布尔，默认 `false`；仅控制 `/books/{book_id}/switch` 路由注册和第 2 轮写入，轮次感知的读取/结算始终启用）、`SRS_WORD_CHECKLIST_ENABLED`（`false`，新用户词汇清单开关；关闭时 GET 返回 `unavailable`，完成/跳过返回 409）。端口按 2026-12-16 对齐：auth 8001、user 8002、srs 8003。

```powershell
cd services/srs-service
go run ./cmd/srsd
```

`GET /healthz` 只证明进程存活；`GET /readyz` 检查 PostgreSQL。冷库启动不会崩，readyz 返回 503 直至库可达。

## B 机部署（2026-12-16 已执行）

- 生词本实现后重新静态构建并安装 `/opt/srs-service/srsd`（sha256 `2c5160a59e9c6c6283ce08932e328a82461132701b952b753b4915176aef5419`，root:root 0755；早期 v2 部署为 `0c4177e` 构建）。systemd `srs-service.service` 以专用 `srs-service` 账户运行，读 `/etc/srs-service/srs-service.env`（root:root 0600，不入库）。模板见 [deploy/srs-service.service](deploy/srs-service.service) 与 [deploy/srs-service.env.example](deploy/srs-service.env.example)。
- 只监听回环 `127.0.0.1:8003`；对外入口是网关 `/srs/*`，`/srs/internal/*` 在网关直接 403/30001。auth-service 为 `srs` 创建的 service client 只配 `users:settings:read,word:internal:read,train:compute` 三项 scope；secret 只写在受保护 env 文件。另给 **read-service** 的 service client 增加 `srs:notebook:write`（仅此客户端；stats-service 没有该 scope），供内部生词本写入。
- 依赖：auth-service `8001`、user-service `8002`、word-service `3002`、train-service `8005` 均已部署并连通（后两者 2026-12-16 上线）。上线冒烟经网关注册一次性用户 → `GET /srs/books` → `POST /srs/books/b_cet4/join` → 设置回读 `current_book_uid=b_cet4` → service token 内部读回一致；无 token 为 401/20001，内部路径经网关 403/30001。完整验收见 [docs/core/05 §1.9](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#19-wordreadtrain-上线与四服务真实链路验收2026-12-16)。

## 鉴权与调用


- 用户路由：`Authorization: Bearer <auth-service 用户 access token>`，按 EdDSA/JWKS 本地验签 `iss/aud/exp/token_use/sub/uid`；用户身份取已验签的数值 `sub`（不是 `uid`），不信任自报用户 ID。`X-User-TZ` 可选，用于本地日界。
- 内部路由：service token；`srs:states:read` 用于状态批量与旧分页，`srs:reviews:export` 用于实际 FSRS 样本导出，`srs:attempts:export` 用于已接受学习动作导出（stats-service 需要该 scope），`srs:notebook:write` 用于内部生词本写入（仅 read-service 持有；`POST /internal/notebook/add` 强制 `source=reading`、数值 `user_id`，见 [srs-notebook-设计稿](../../docs/historyDesign/services/srs-service/design/srs-notebook-设计稿.md)）。
- 出站：user/word 走 service token；user 的 `PUT /users/me/settings` 用当前请求的用户 token 透传。train `compute-batch` 走 service token（同 `train:compute`）；正常 answer 不调 train，只在批次结算时一次提交同一 plan 的全部 pending normal attempts（≤50）。train 超时/失败/空 S/D/结果不齐时 **fail-closed**：`503/90002` 并回滚整条 answer 或整批不写，**不降级写空 FSRS、不返回 `degraded:true`**；srs 新流程永不调用单条 `/train/fsrs/compute`。`instant` 永远不调 compute。
- word 的 `POST /words/internal/batch` 依本 PR 扩展携带 `freq_band` / `freq_rank`；缺失词回落 band 2 并打 warning。

## 已知边界与未决项

- **新用户词汇清单默认关闭**：`SRS_WORD_CHECKLIST_ENABLED=false` 时 GET 返回 `state=unavailable`；完成/跳过 409。开启后只对 `user_words`/`study_plans`/`study_attempts` 均无记录的当前书用户开放；样本只读，complete 同事务写 completed 快照与已勾词的 skipped `user_words`（复用秒了 helper），skip 只写 skipped 快照。已完成后精确重放的同一提交返回原快照，不重写之后被逐词恢复的行。恢复接口只删当前用户的 skipped 行，不动 attempts/review_records/计划/清单快照，不依赖 word-service 可用。上线前须按 `db/README.md` 应用 `202612242330__srs__vocab_checklist_states.sql` 并重放 baseline；学习/enter/answer/next/清单/恢复共用同一 per-user advisory 锁。
- **生词本自动候选（2026-12-24 增量，无 DDL）**：`notebook_entries` 已获 owner 批准并建表；公开 list/add/delete 与内部 add 已上线，read 已改走 service token，2026-12-16 网关真实验收 69/69 通过（[docs/core/05 §1.13](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#113-srs-service-生词本实现上线与真实数据验收2026-12-16)）。写入仍只动收藏，不创建 `user_words` / `review_records` / `daily_draws`，不写 FSRS 字段，不调 train，也不直接改变统计/连续天数；但 `POST /study/enter` 真正新建今日计划时，到期复习先排，剩余新词名额优先取当前用户 active 收藏中未学、未 skipped、无 pending 的词，按 `added_at ASC, word_uid ASC` 最多取 `min(有效候选数, needNew, floor(N/2))` 个，不足才走当前书 `word_uids` 的三池 5:3:2（抽签前剔除已选生词本词）。计划总额不超过 `planned_n`，新词部分不超过 `needNew`；候选不足时 `total_items` 可小于 `planned_n`，不补抽。收藏不消耗，学成不自动移出生词本；移出生词本或学成/秒了后失去后续新词候选资格，但已生成的今日计划不改；不保证次日一定学到。详见 [docs/design/31](../../docs/design/31-生词本接入学习闭环设计稿.md)。
- **历史降级样本**：旧版本曾在 compute 不可用时写过 S/D 为空的 `review_records`；baseline 没有 `degraded` 列，不能靠 interval 是否相等猜测。统一流程 v3 的 pending 不写 FSRS，结算严格 fail-closed，新写入的记录都是 compute 成功样本。

## 接口速查（前缀 `/srs`）

用户 token：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/books`、`/books/{book_id}` | 词书列表/详情（含学习进度与频段剩余） |
| POST | `/books/{book_id}/join` | 加入并设为当前书（写 user-service）；不建计划、不重置今日计划 |
| POST | `/books/{book_id}/switch` | 换书并判定是否重开今日计划；仅 `SRS_BOOK_SWITCH_RESET_ENABLED=true` 时注册；默认关闭时该路由 404 |
| GET | `/today` | 只读今日 `StudyView`；不建计划、不抽词、不改任何表 |
| POST | `/study/enter` | 建/恢复今日当前计划并返回 `StudyView`；已有当前计划原样返回；新建时到期复习先排，余下新词名额优先有效生词本收藏（未学、未 skipped、无 pending，按 `added_at ASC, word_uid ASC`，最多 `min(有效候选数, needNew, floor(N/2))`），不足才按当前书三池 5:3:2 补未学新词（剔除已选生词本词） |
| POST | `/study/answer` | 三选一提交：`{word_uid,choice:instant/unknown/known,elapsed_ms,operation_id}`；成功返回最新 `StudyView`，成功即进同词 detail，计完成；正常选择写 pending，最后一条可能触发同事务 compute-batch；`instant` 直接跳过并进入秒杀名单（可在名单逐词恢复），不调 compute |
| POST | `/study/next` | 详情页「下一个」：`{word_uid}`；只接受当前 `phase=detail` 队首，置 done 并前进/closed；永不调 compute |
| GET | `/quick-known` | 秒杀名单：`page/page_size` 默认 1/20（1–100），返回 `items[{word_id,skipped_at,word:WordRef|null}],page,page_size,total`；word-service 不可用 503/90002 |
| POST | `/quick-known/{word_id}/restore` | 逐词恢复：无 body；只删除当前用户该词的 skipped `user_words` 行，返回 `{word_id,restored}`；幂等，未跳过/无记录 `restored:false`，不要求 word-service 可用 |
| GET | `/word-checklist` | 新用户词汇清单（flag 默认关）：`data={state,checklist_version,book_id,items:[{word_id,lemma}],result}`；`state=available|completed|skipped|unavailable`；`available` 为当前书/当前用户重算的非空样本（最多 30）；`completed` 时 `result={checked_word_ids,checked_count,completed_at}`、`items:[]` 且保留提交时的版本/书，`skipped`/`unavailable` 时 `result:null`、`items:[]`；只读；word-service 不可用 503/90002 |
| POST | `/word-checklist/complete` | 提交 `{checklist_version,book_id,checked_word_ids}`（三字段必填，`checked_word_ids` 可为 `[]`，不可缺失/`null`）；同事务重算样本、写 `completed` 快照与已勾词的秒了行；完全相同的幂等重放返回原快照且不重写之后已被恢复的词；冲突/过期 409/10002，勾选词不在当前样本 400/10001 |
| POST | `/word-checklist/skip` | `{checklist_version,book_id}`；幂等写 `skipped` 状态、不写 `user_words`；不调用 word-service；完成后/版本或书不符/不满足资格 409/10002 |
| GET | `/state/{word_id}` | 学习状态；无记录或仅秒了返回 mastery=new（可带 skipped_at） |
| GET | `/streak` | 当前/最长连续天数与今日是否活跃 |
| GET/POST/DELETE | `/notebook`、`/notebook/add`、`/notebook/{word_id}` | 生词本：列表+分页/source 过滤、添加/重加（upsert）、软删（幂等），已实现，见 [API.md §6](API.md)；有效 active 收藏自动成为后续新建每日计划的新词优先候选 |

换书重开（2026-12-24，[设计稿](design/srs-book-switch-reset-设计稿.md)）：

- `POST /books/{book_id}/switch` 无业务请求体，返回原 `join` 的书信息，另加 `today_plan_action`（`no_plan | same_book | reset_created | already_reset`）和当前 `study`。它先写并读回 `current_book_uid`，再只按当前计划的 `book_uid/round_no` 判定；`no_plan`、`same_book`、`already_reset` 只设当前书，不改计划、不抽词、不调 word/train。
- 仅有效当天当前计划为第 1 轮且目标书不同才在用户事务内归档旧轮（`superseded_at`）并建 `round_no=2`。同一当地日最多一轮重置、最多两行计划；并发由用户级 advisory lock（与后续 `study/enter`/生词本共用）、当前计划行锁和新唯一约束兜底，后到请求返回 `already_reset`/`same_book`，不建第 3 轮、不冒 500。旧轮、items、attempts、review_records 与 FSRS 状态保留；新轮 `planned_n` 用触发时设置 clamp(5..50)，复制旧轮日期/时区；不调 compute，到期结算跨全部轮次。
- `StudyView` 新增 `book_uid` 与 `round_no`（无计划均 `null`），前端据此标明今日计划书，不能拿 `current_book_uid` 推断。确认文案与失败后 `GET /today` 恢复、可安全重试要求见设计稿 §2.2。
- 发布兼容：`SRS_BOOK_SWITCH_RESET_ENABLED=false` 不能替代停机/expand-contract，因为新 migration 删掉的旧唯一约束是旧二进制 `ON CONFLICT(user_id, local_date)` 所依赖的。按设计稿 §2.10 停止旧写进程→DDL→部署 round-aware（flag off）→冒烟→前端上线→开 flag；或加列/CHECK（expand）→部署 round-aware flag off→确认旧实例退出后删旧约束/建新约束（contract）。DDL 见 [202612242220](../../db/migrations/202612242220__srs__book_switch_rounds.sql)，baseline 已同步。**开 flag 前还须单独落设计稿 §2.9 的已认证用户级限流**（阈值/归属另评）；本 PR 不改网关，现有 `/srs` 仍没有服务级限流，不能把开关当防滥用措施。

service token：

| 方法 | 路径 | scope |
|---|---|---|
| POST | `/internal/states/batch` | `srs:states:read`；请求 `{user_id, word_ids:[]}`，ID 去重保序，按请求顺序仅返已有学习状态的词 |
| GET | `/internal/states/{user_id}` | `srs:states:read`；旧分页端点，已标 deprecated，请改用 batch |
| GET | `/internal/reviews/export` | `srs:reviews:export`；`user_id/since/until/page/page_size`，含 v2 训练导出追加字段 |
| GET | `/internal/study-attempts/export` | `srs:attempts:export`；`user_id/since/until/page/page_size`，返回已接受动作白名单 |
| POST | `/internal/notebook/add` | `srs:notebook:write`（仅 read-service）；body 数值 `user_id` + `word_id` + `source=reading`，同 add 响应 |

### 与旧契约的重要差异

- 没有服务端 `session_id` / `cursor` / `expires_at`；断点就是服务端计划项状态，`current_head` 始终只有一个。
- 旧 `/draw`、`/session/*`、`/skip/{word_id}` 已退役；`GET /today` 只读，`POST /study/enter` 才建计划。提交带 `operation_id`，重试幂等；状态/幂等冲突返 409/10002，compute 不可用返 503/90002。
- 统一流程的「秒了」是 `POST /srs/study/answer` 的 `choice=instant`（任何词可用；跳过、计完成一项、入秒杀名单，可在名单逐词恢复），不再有旧的新词专属 `POST /study/quick-known`。旧 `/skip/{word_id}` 路由仍旧 404，不复活。旧 `learn-complete` / `grade` / `POST quick-known` 同版退役；新的 `GET /quick-known` 是秒杀名单（只读查询），逐词恢复走 `POST /quick-known/{word_id}/restore`。生词本词秒了后退出新词候选，但收藏保留。
- `/internal/states/{user_id}` 不再是旧的「批量按 ID」端点；批量用 `POST /internal/states/batch`，旧端点仅为兼容保留分页并响应 `deprecated:true`。
- `/internal/reviews/export` 在旧字段外追加 `state_before/state_after/difficulty_before/difficulty_after/elapsed_days/scheduled_days/model_kind/fsrs_version`；`fsrs_version` 暂为 null（train 返回字符串 `params_version`，映射待定）。

## 验证

```powershell
cd services/srs-service
go test ./...
```

不设置环境变量时，真实库仓储用例自动 skip；其余是纯领域测试（无 mock）。回放 `db/baseline/03-svc_srs.sql` 后，指向**测试库**运行：

```powershell
$env:SRS_TEST_DATABASE_URL='postgres://…/svc_srs?sslmode=disable'
go test ./internal/repo -run TestRepoAgainstRealPostgres -v
```

统一学习流程 v3 上线前验证（2026-12-19，本地/临时库；上线后真实网关 E2E 见 [docs/core/05 §1.24](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#124-统一学习流程-v3-上线与验收2026-12-19已部署)）：以旧 baseline → `202612190800__srs__unified_study_flow.sql` 回放出的临时 PostgreSQL 库，并另用更新后的 `db/baseline/03-svc_srs.sql` 回放对照；在迁移库上 `go test -json ./... -count=1` → **54 个顶层测试 PASS / 0 SKIP / 0 FAIL**（含子测试共 137 个 pass）。真实库用例覆盖：全计划一批结算（三选一评分与边界）、`instant` 跳过/入秒杀名单（可逐词恢复）/计完成/不调 compute、末答结算失败整条回滚与同 op 重试、午夜 sweeper 只结已完成子批与零完成不调、按 plan 时区到期、跨日 enter 先结算并建新计划、review 批送入已存 FSRS、跨时区切日不重抽 pending、状态/streak/导出/生词本回归。它不验证 JWT/JWKS 或 user/word 的跨服务部署连通性。
新用户词汇清单与逐词恢复验证（2026-12-24，临时 PostgreSQL 19 集群）：以当前 `db/baseline/03-svc_srs.sql` 回放 → 11 张表、owner `svc_srs`；以旧 baseline 回放后应用 `db/migrations/202612242330__srs__vocab_checklist_states.sql` → 11 张表；两库 `vocab_checklist_states` 的列/约束查询结果一致。以 baseline 库为 `SRS_TEST_DATABASE_URL` 运行 `go test -json ./... -count=1`：**77 个顶层测试 PASS / 0 SKIP / 0 FAIL（含子测试共 211 pass）**、6 个测试包 ok，`go vet ./...` 与 `go build ./...` 通过。新增用例覆盖：分池确定性/不补位/空 lemma、缺 band 与越界 band（0/4/-1，只接受 1..3）剔除；available/unavailable 矩阵与老用户；complete/skip/恢复幂等与 409；版本/换书/样本外校验；故障注入整事务回滚；跨用户隔离；恢复不依赖 word-service、恢复后重放原 complete 不重写；complete 与 enter 的并发竞争、restore 使用同一 per-user advisory 锁的阻塞验证。
生词本接入学习闭环增量（2026-12-24，合入 main 前，本地临时库）：在按 baseline 回放的临时库上 `go test ./... -count=1` → **76 个顶层测试 PASS / 0 SKIP / 0 FAIL**（含子测试 107 个 pass），`gofmt` 通过。新增真实库用例覆盖：生词本优先候选与 FIFO/去重、N/2 上限、N 小/复习占满/书池不足补位、学成/秒了退出、pending 排除、已生成今日计划不改、次日重新判定、书内/跨书进度与复习闭环、add/remove 并发锁顺序。无 DDL；不验证 JWT/JWKS 或真实部署网关。
PR #122 合并 main（`1904610`）后复验（2026-12-25，临时 PostgreSQL，按 `db/baseline/03-svc_srs.sql` 回放得到 11 张表且均为 `svc_srs`）：`go test -json ./... -count=1` → **104 个顶层测试 PASS / 1 FAIL / 0 SKIP**（含子测试 161 个 pass）。唯一失败为原有 `TestRepoAgainstRealPostgres` 的 `AddedAt` 时钟断言（`UpsertNotebook` 写入成功）：测试库时钟比本机快约 2.6 秒，超过用例的本机 `now()+1s` 上限；该测试与 `UpsertNotebook` 写入路径均未被本次合并改动，其余包全过。不设 `SRS_TEST_DATABASE_URL` 时 `go test ./... -count=1` 全过。
历史验证：v2 学习流程（2026-12-17）无测试库 **40 PASS / 4 SKIP / 0 FAIL**，迁移临时库 **44 PASS / 0 SKIP / 0 FAIL**；秒了增量（2026-12-18，未部署）无测试库 **40 PASS / 8 SKIP / 0 FAIL**，迁移临时库 **48 PASS / 0 SKIP / 0 FAIL**（所有历史数字均来自当时的旧流程代码与测试；v3 已退役旧三 POST）。
