# srs-service

间隔复习服务。v2 实现为 Go（chi + pgx），只读写本服务的 v2 四表，并向 user / word / train-service 发 HTTP 请求。设计依据：[srs-service v2 重写设计稿](design/srs-service-v2重写设计稿.md)（[PR #57](https://github.com/Taler97/retain-the-word/pull/57) 已合并）。调用方接口见 [API.md](API.md)。

> 状态：v2 Go 已通过 [PR #58](https://github.com/Taler97/retain-the-word/pull/58) 合并，**尚未部署**。当前 Python 过渡实现仍留在仓库，冻结不新增功能；本目录的 `cmd/`、`internal/` 是 v2 Go 实现。与 user-service v2 的选书/设置链路已在临时环境用真实 auth-service token/SRS smoke 验证（见 [docs/05 §1.7](../../docs/05-progress.md)）；完整四服务联调与部署仍见下方「已知阻塞」。

## 结构

| 路径 | 职责 |
|---|---|
| `cmd/srsd/main.go` | 唯一入口：配置、连接池、HTTP server、优雅退出 |
| `internal/config` | 环境变量配置，启动时校验必填项 |
| `internal/httpapi` | 路由、用户/服务鉴权、统一信封与错误映射 |
| `internal/service` | 词书、抽词、today、会话、新词/复习提交、跳过、状态、连续天数、内部读写 |
| `internal/domain` | 纯规则：确定性分层抽词、时间边界、降级间隔、连续天数；有单测 |
| `internal/repo` | 只用 `pgx` 访问 `books` / `user_words` / `review_records` / `daily_draws` |
| `internal/clients` | user / word / train 的真实 HTTP 适配器 |
| `internal/auth` | auth-service JWKS 本地验签（EdDSA）、service token 客户端缓存 |

旧 Python 的 `app/`、`tests/`、`pyproject.toml` 对应 v1 的十张旧表，不能连当前 v2 库；切换完成后再删除，当前只作冻结实现参考。

## 运行

必填：

| 变量 | 说明 |
|---|---|
| `SRS_DATABASE_URL` | `svc_srs` 的 PostgreSQL DSN |
| `SRS_AUTH_BASE_URL` | auth-service 根地址，也用于 `/auth/service-token` |
| `SRS_AUTH_JWKS_URL` | 可省；默认 `{SRS_AUTH_BASE_URL}/auth/.well-known/jwks.json` |
| `SRS_SERVICE_CLIENT_ID` / `SRS_SERVICE_CLIENT_SECRET` | auth-service 分配给 srs 的 service client |

常用可选变量：`SRS_LISTEN_ADDR`（默认 `:8003`）、`SRS_AUTH_ISSUER`（`auth-service`）、`SRS_AUTH_AUDIENCE`（`retain-the-word`）、`SRS_USER_SERVICE_URL`（默认 `http://127.0.0.1:8002`）、`SRS_WORD_SERVICE_URL`（默认 `http://127.0.0.1:3002`）、`SRS_TRAIN_SERVICE_URL`（默认 `http://127.0.0.1:8005`）、`SRS_TRAIN_TIMEOUT_MS`（300）、`SRS_TRAIN_RETRIES`（1）、`SRS_DEFAULT_TZ`（`Asia/Shanghai`）、`SRS_DEFAULT_DAILY_NEW_WORDS`（20）、`SRS_DEFAULT_HINT_ENABLED`（`true`）、`SRS_DEFAULT_MODEL_KIND`（`universal`）。端口按 2026-12-16 对齐：auth 8001、user 8002、srs 8003；`internal/config/config_test.go` 覆盖这些默认值与显式覆盖。

```powershell
cd services/srs-service
go run ./cmd/srsd
```

`GET /healthz` 只证明进程存活；`GET /readyz` 检查 PostgreSQL。冷库启动不会崩，readyz 返回 503 直至库可达。

## 鉴权与调用

- 用户路由：`Authorization: Bearer <auth-service 用户 access token>`，按 EdDSA/JWKS 本地验签 `iss/aud/exp/token_use/sub/uid`；用户身份取已验签的数值 `sub`（不是 `uid`），不信任自报用户 ID。`X-User-TZ` 可选，用于本地日界。
- 内部路由：service token；`srs:states:read` 用于状态批量与旧分页，`srs:reviews:export` 用于导出，`srs:notebook:write` 预留给生词本写入（表未获批，当前都是 501）。
- 出站：user/word 走 service token；user 的 `PUT /users/me/settings` 用当前请求的用户 token 透传。train `compute` 走 service token，超时/重试后仍失败就**降级不本地计算 FSRS**。
- word 的 `POST /words/internal/batch` 依本 PR 扩展携带 `freq_band` / `freq_rank`；缺失词回落 band 2 并打 warning。

已知阻塞（需相关 owner 处理，不是 srs 可自行绕过）：

1. 生词本扩展表（`notebook_entries`）没有获批，所有生词本接口返回 501；未改 baseline，也不越权建表。
2. **尚未完成四服务部署验收**：2026-12-16 的临时环境已用真实 auth-service 用户 token 与 SRS 选书跑通 user-service `PUT /users/me/settings`、内部 service token 读回 `current_book_uid`，但未在 B 机部署四个常驻服务或出完整上线验收。之前 user-service Python/旧表/FK 阻塞已按 owner 决定清理：Go v2 设置服务已落地，`users`/`current_book_id`/旧 FK 已删除，SRS 不直连 `svc_user`。
3. **降级样本不可识别**：baseline 的 `review_records` 没有 degraded 列，导出字段也不含 degraded；成功与降级写出的记录只能在运行时响应区分，训练数据过滤降级样本尚缺数据层方案。没有获准改表前不写迁移。

## 接口速查（前缀 `/srs`）

用户 token：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/books`、`/books/{book_id}` | 词书列表/详情（含学习进度与频段剩余） |
| POST | `/books/{book_id}/join` | 加入并设为当前书（写 user-service） |
| GET | `/today` | today 分组：again / due / new，含 backlog 与 effective 新词数 |
| POST | `/draw` | 生成本日新词包；可显式指定书 |
| GET | `/session/new` | 当前抽取快照、cursor 与剩余新词；可带 `?cursor=` 校验，过期/不匹配 409 |
| POST | `/session/new/submit` | 提交当前 cursor 指向的新词自评，事务推进 cursor |
| GET | `/session/review` | 当前到期复习集合（最多 500 条；每次按当前到期重取） |
| POST | `/session/review/submit` | 提交评分（可带 hint_level）；真实调 train compute，失败降级 |
| POST | `/skip/{word_id}` | 仅可跳过当前 cursor 指向的新词；记 skipped，不退回未学 |
| GET | `/state/{word_id}` | 学习状态；无记录或仅跳过返回 mastery=new |
| GET | `/streak` | 当前/最长连续天数与今日是否活跃 |
| GET/POST/DELETE | `/notebook`、`/notebook/add`、`/notebook/{word_id}` | 当前 501，阻塞见上 |

service token：

| 方法 | 路径 | scope |
|---|---|---|
| POST | `/internal/states/batch` | `srs:states:read`；请求 `{user_id, word_ids:[]}`，ID 去重保序，按请求顺序仅返已有学习状态的词 |
| GET | `/internal/states/{user_id}` | `srs:states:read`；旧分页端点，已标 deprecated，请改用 batch |
| GET | `/internal/reviews/export` | `srs:reviews:export`；`user_id/since/until/page/page_size`，含 v2 训练导出追加字段 |
| POST | `/internal/notebook/add` | `srs:notebook:write`；当前 501 |

### 与旧契约的重要差异

- 没有服务端 `session_id` / `expires_at`；新词续学用 `daily_draws.cursor`，复习每次重新取到期集合。
- `/today`、`/draw`、会话及提交响应采用设计稿 v2 字段；写操作冲突返回 HTTP 409，由前端刷新后重试。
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

该集成用例在真实 PostgreSQL 事务里验证抽词唯一键/cursor 乐观推进、学习/跳过状态、到期计数、review 追加、batch 状态、导出分页及时间过滤；只清理自己唯一命名的 fixture。它不会验证 JWT/JWKS、user/word/train HTTP 语义或跨服务部署连通性。`go test ./internal/config` 另外验证默认端口/URL 与显式覆盖；跨服务连通性见 docs/05 §1.7 的临时环境 smoke，尚未部署。
