# srs-service

间隔复习服务。v2 实现为 Go（chi + pgx），只访问本服务的 `books` / `user_words` / `review_records` / `notebook_entries` 与 `study_plans` / `study_plan_items` / `study_attempts`，并向 user / word / train-service 发 HTTP 请求。设计依据：[srs-service v2 重写设计稿](design/srs-service-v2重写设计稿.md)（[PR #57](https://github.com/Taler97/retain-the-word/pull/57) 已合并）；学习流程按 [PR #74 的 v2 落地设计稿](../../docs/22-v2学习流程-后端落地设计稿.md)；新词「秒了」按 [docs/25](../../docs/25-秒了-设计稿.md)。调用方接口见 [API.md](API.md)。

> 状态：v2 Go 已通过 [PR #58](https://github.com/Taler97/retain-the-word/pull/58) 合并，并在 B 机部署（2026-12-16，systemd `srs-service.service`，`/opt/srs-service/srsd`，回环 `127.0.0.1:8003`，网关 `/srs/*`）。旧 Python 实现已删除；`cmd/`、`internal/` 是唯一实现。已并入 [PR #74](https://github.com/Taler97/retain-the-word/pull/74) 的固定计划、`study/enter`、`study/learn-complete`、`study/grade` 与 attempts 导出。当前实现新增 `POST /srs/study/quick-known`（新词「秒了」永久退出），**尚未部署**；合并前以 [docs/02 §4](../../docs/02-api-contract.md) 与 [API.md](API.md) 为准。此前部署版的选词→首评→复习链路与生词本 69/69 真实验收见 [docs/05 §1.9](../../docs/05-progress.md)、[§1.13](../../docs/05-progress.md)。按 D2/D6，生词本只做收藏，不会自动进入复习队列。

## 结构

| 路径 | 职责 |
|---|---|
| `cmd/srsd/main.go` | 唯一入口：配置、连接池、HTTP server、优雅退出 |
| `internal/config` | 环境变量配置，启动时校验必填项 |
| `internal/httpapi` | 路由、用户/服务鉴权、统一信封与错误映射 |
| `internal/service` | 词书、today 只读、固定计划建/恢复、学完、快捷退出与评级提交、状态、连续天数、内部读写 |
| `internal/domain` | 纯规则：队列状态机、确定性分层抽词、时间边界、连续天数；有单测 |
| `internal/repo` | 只用 `pgx` 访问 `books` / `user_words` / `review_records` / `notebook_entries` / `study_plans` / `study_plan_items` / `study_attempts`；`daily_draws` 仅保留历史数据 |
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

常用可选变量：`SRS_LISTEN_ADDR`（默认 `:8003`）、`SRS_AUTH_ISSUER`（`auth-service`）、`SRS_AUTH_AUDIENCE`（`retain-the-word`）、`SRS_USER_SERVICE_URL`（默认 `http://127.0.0.1:8002`）、`SRS_WORD_SERVICE_URL`（默认 `http://127.0.0.1:3002`）、`SRS_TRAIN_SERVICE_URL`（默认 `http://127.0.0.1:8005`）、`SRS_TRAIN_TIMEOUT_MS`（300）、`SRS_TRAIN_RETRIES`（1）、`SRS_DEFAULT_TZ`（`Asia/Shanghai`）、`SRS_DEFAULT_DAILY_REMEMBER_LIMIT`（20，v2 今日记住上限 N）、`SRS_DEFAULT_HINT_ENABLED`（`true`）、`SRS_DEFAULT_MODEL_KIND`（`universal`）。端口按 2026-12-16 对齐：auth 8001、user 8002、srs 8003。

```powershell
cd services/srs-service
go run ./cmd/srsd
```

`GET /healthz` 只证明进程存活；`GET /readyz` 检查 PostgreSQL。冷库启动不会崩，readyz 返回 503 直至库可达。

## B 机部署（2026-12-16 已执行）

- 生词本实现后重新静态构建并安装 `/opt/srs-service/srsd`（sha256 `2c5160a59e9c6c6283ce08932e328a82461132701b952b753b4915176aef5419`，root:root 0755；早期 v2 部署为 `0c4177e` 构建）。systemd `srs-service.service` 以专用 `srs-service` 账户运行，读 `/etc/srs-service/srs-service.env`（root:root 0600，不入库）。模板见 [deploy/srs-service.service](deploy/srs-service.service) 与 [deploy/srs-service.env.example](deploy/srs-service.env.example)。
- 只监听回环 `127.0.0.1:8003`；对外入口是网关 `/srs/*`，`/srs/internal/*` 在网关直接 403/30001。auth-service 为 `srs` 创建的 service client 只配 `users:settings:read,word:internal:read,train:compute` 三项 scope；secret 只写在受保护 env 文件。另给 **read-service** 的 service client 增加 `srs:notebook:write`（仅此客户端；stats-service 没有该 scope），供内部生词本写入。
- 依赖：auth-service `8001`、user-service `8002`、word-service `3002`、train-service `8005` 均已部署并连通（后两者 2026-12-16 上线）。上线冒烟经网关注册一次性用户 → `GET /srs/books` → `POST /srs/books/b_cet4/join` → 设置回读 `current_book_uid=b_cet4` → service token 内部读回一致；无 token 为 401/20001，内部路径经网关 403/30001。完整验收见 [docs/05 §1.9](../../docs/05-progress.md)。

## 鉴权与调用


- 用户路由：`Authorization: Bearer <auth-service 用户 access token>`，按 EdDSA/JWKS 本地验签 `iss/aud/exp/token_use/sub/uid`；用户身份取已验签的数值 `sub`（不是 `uid`），不信任自报用户 ID。`X-User-TZ` 可选，用于本地日界。
- 内部路由：service token；`srs:states:read` 用于状态批量与旧分页，`srs:reviews:export` 用于实际 FSRS 样本导出，`srs:attempts:export` 用于已接受学习动作导出（stats-service 需要该 scope），`srs:notebook:write` 用于内部生词本写入（仅 read-service 持有；`POST /internal/notebook/add` 强制 `source=reading`、数值 `user_id`，见 [srs-notebook-设计稿](design/srs-notebook-设计稿.md)）。
- 出站：user/word 走 service token；user 的 `PUT /users/me/settings` 用当前请求的用户 token 透传。train `compute` 走 service token；首评与最终通过的旧词复习遇到超时/失败/空 S/D 时 **fail-closed**，返回 `503/90002` 且不写状态、不推进队首，**不再降级写空 FSRS 或返回 `degraded:true`**。
- word 的 `POST /words/internal/batch` 依本 PR 扩展携带 `freq_band` / `freq_rank`；缺失词回落 band 2 并打 warning。

## 已知边界与未决项

- **生词本已实现，但不进入复习队列**：`notebook_entries` 已获 owner 批准并建表；公开 list/add/delete 与内部 add 已上线，read 已改走 service token，2026-12-16 网关真实验收 69/69 通过（[docs/05 §1.13](../../docs/05-progress.md)）。按已批准设计 D2/D6，生词本只做收藏，不创建 `user_words` / `review_records` / `daily_draws`，也不调用 train；因此 docs/04 原 P0 判定第 2 条的“加入生词本→次日复习队列”后半段仍未实现、不能算整条通过，需要另行设计验收。
- **历史降级样本**：旧版本曾在 compute 不可用时写过 S/D 为空的 `review_records`；baseline 没有 `degraded` 列，不能靠 interval 是否相等猜测。v2 首评/最终通过已 fail-closed，新写入的记录都是 compute 成功样本。

## 接口速查（前缀 `/srs`）

用户 token：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/books`、`/books/{book_id}` | 词书列表/详情（含学习进度与频段剩余） |
| POST | `/books/{book_id}/join` | 加入并设为当前书（写 user-service） |
| GET | `/today` | 只读今日 `StudyView`；不建计划、不抽词、不改任何表 |
| POST | `/study/enter` | 建/恢复今日固定计划并返回 `StudyView`；已有计划原样返回 |
| POST | `/study/learn-complete` | 学完当前新词：`{word_id,operation_id}`；入队尾待首次回忆，不写 FSRS |
| POST | `/study/quick-known` | 当前新词快捷「秒了」：`{word_id,operation_id}`；永久退出，置 `done_remembered` 并占 1 个名额，不调 compute |
| POST | `/study/grade` | 当前队首评分：`{word_id,rating,operation_id,hint_level?}`；按服务端阶段处理 |
| GET | `/state/{word_id}` | 学习状态；无记录或仅跳过返回 mastery=new |
| GET | `/streak` | 当前/最长连续天数与今日是否活跃 |
| GET/POST/DELETE | `/notebook`、`/notebook/add`、`/notebook/{word_id}` | 生词本：列表+分页/source 过滤、添加/重加（upsert）、软删（幂等），已实现，见 [API.md §6](API.md) |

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
- 新词「秒了」（`quick-known`）写 `user_words.skipped_at` 换取永久退出，但不是旧 `/skip/{word_id}` 路由（仍旧 404），也不改变队列占名额规则；旧 `/skip` 不复活。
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

v2 学习流程验证（2026-12-17）：不设测试库时 `go test -count=1 -v ./...` 为 **40 PASS / 4 SKIP / 0 FAIL**；用旧 baseline → `202612172230__srs__study_plans.sql` 与更新后的 baseline 分别回放到两个临时 schema（均 8 表、90 列，列差异 0），再把 `SRS_TEST_DATABASE_URL` 的 `search_path` 指向迁移后的临时 schema，`go test -count=1 -v ./...` 为 **44 PASS / 0 SKIP / 0 FAIL**，随后删除临时 schema，未改本机 `public` 现有 10 张旧表。真实库用例覆盖固定计划建/恢复、队尾学习/首次回忆、到期复习、again 回队尾、幂等重放/冲突、compute 失败回滚、attempts 导出、状态/streak 以及生词本回归；只清理自己唯一命名的 fixture。它不会验证 JWT/JWKS、user/word/train HTTP 语义或跨服务部署连通性。`go test ./internal/config` 另外验证默认端口/URL 与显式覆盖；B 机部署冒烟见 docs/05 §1.8。

秒了增量验证（2026-12-18，未部署）：无测试库 `go test -count=1 -v ./...` → **40 PASS / 8 SKIP / 0 FAIL**；旧 baseline → `202612182115__srs__quick_known.sql` 后以临时迁移库（`SRS_TEST_DATABASE_URL`）跑全包 → **48 PASS / 0 SKIP / 0 FAIL**，新增 4 个 quick-known 集成用例（永久退出与名额、守卫无写、并发单一接受、次日不重抽）。旧 baseline → migration 与更新 baseline 的结构签名一致（182 行）；约束探针接受 `quick_known`+NULL、拒绝 `quick_known`+`good`。未涉及 B 机真库。
