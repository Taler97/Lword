# read-service

文章库、阅读前分析、画布标注、生词率计算。

## 技术栈

**TypeScript + Node.js**（2026-12-15 定，2026-12-16 落地）：Node.js 22（`engines >=22.11`）+ TypeScript 5.7 + Fastify 5 + zod 3 + Kysely 0.27（driver `pg`）+ vitest 2。

- 选型理由：文章 `body_json`、画布标注与视图状态是整块 JSON 文档，配合乐观锁并编排 word / srs 调用；TypeScript 对 JSON 形状与下游接口的表达最自然，也便于与前端共享类型。
- **鉴权**：作为资源服务校验 `auth-service` 签发的 access token（远端 JWKS + `JWT_ISSUER` / `JWT_AUDIENCE`，总是非对称密钥；见 `src/http/auth.ts` 的 `createJwksVerifier`）；调用 word / srs 的内部接口使用预签发的 service token（`SERVICE_TOKEN`）。
- SQL 全部走 Kysely builder；上游设计稿里写的 `node-pg-migrate` 暂不需要——本服务 P0 没有新增表，baseline 即现状。

## 职责

- 文章库（内置分级 + P1 用户导入）
- 阅读前报告：总词数、生词率徽章、生词预览、一键加生词本
- 生词率计算（词元去重口径）：调 word 归一 + 调 srs 查学习状态
- 画布阅读器：标注工具集（高亮/下划线/圈选/便签/连线/画笔）、缩放平移、自动保存、隐藏标注
- 划词查询
- P1：句子/短语翻译；P2：LLM 单句语法拆分

## 不做

- 不生产或修改词条（复用 word-service）
- 不影响复习调度、不存 FSRS 数据
- **绝对不能**直接写 srs 的表——加生词本走 `srs-service` 公开接口
- 不在本地实现 word 的归一逻辑与 srs 的生词判定（下游不可用时降级，不兜底）

## 目录索引

| 路径 | 职责 |
|---|---|
| `src/server.ts` | 进程入口：读取配置、建连接池与下游客户端、`listen`、优雅退出 |
| `src/app.ts` | 组装 Fastify：请求 ID / 超时 / 日志、并发与限流守卫、鉴权钩子、`/healthz`·`/readyz`、错误信封、挂路由 |
| `src/config.ts` | 环境变量解析与校验（数字/超时/开关），非法即启动失败 |
| `src/cache.ts` | 进程内 TTL + LRU 缓存（`max` / `ttlMs` 可注入时钟，便于单测） |
| `src/http/errors.ts` | 错误码表（与 word-service 一致）、统一信封 `{code,message,data}`、`toErrorResponse` |
| `src/http/auth.ts` | `TokenVerifier` 接口、`createJwksVerifier`（jose 远端 JWKS，校验 iss/aud）、`authHooks` / `requireUserId` / `requireService` |
| `src/http/guards.ts` | 全局并发上限与令牌桶限流（`acquire` / `release` / `RateLimiter`） |
| `src/http/routes/articles.ts` | 文章列表、详情 |
| `src/http/routes/reading.ts` | 阅读前报告、实时生词率、画布 GET/PUT、划词 lookup、生词本 notebook |
| `src/service/readings.ts` | 编排层：正文解析缓存、states 视图缓存、生词率计算、降级标记、画布快照 |
| `src/domain/body.ts` | 纯函数：`parseBody`、`distinctLemmas`、`countOccurrences`、`wordCount` |
| `src/domain/rate.ts` | 纯函数：生词率口径、可读性分级、舒适带、两种排序（推荐 / 最新） |
| `src/domain/canvas.ts` | 纯函数：标注 JSON v1 校验（range 越界、画笔最少两点、便签必须有字、条数与体积上限） |
| `src/domain/time.ts` | 整篇阅读时长估算（按 `READING_WPM`） |
| `src/query/db.ts` | 连接池与 Kysely 实例；`Database` 四张表的类型 |
| `src/query/repository.ts` | `ReadRepository` 接口（不暴露 SQL 方言） |
| `src/query/kysely-repository.ts` | Kysely 实现：列表/详情查询、`canvas_version` 乐观锁写入（撞唯一键按冲突处理） |
| `src/clients/word.ts` | `WordPort` + HTTP 实现：`normalize`（划词）、`batch`（预览取词简版，按 100 分块） |
| `src/clients/srs.ts` | `SrsPort` + HTTP 实现：`internal/states/batch`（按 2000 分块）、`notebook/add`（带 `x-user-id` + 内部 token） |
| `test/unit/` | 生词率黄金用例 1–9、正文解析、标注校验 |
| `test/contract/` | 应用级测试：鉴权、信封、8 条路由的成功/降级/错误路径（假 repo + 假下游，不连库） |
| `design/阅读服务-后端设计稿.md` | 设计依据：契约、口径、缓存与降级策略、交付切片 |
| `db/`（仓库根） | 表结构在 `db/baseline/05-svc_read.sql`，本服务不新增迁移 |

## 接口

8 条 P0 接口，前缀 `/read`。路径表见 [docs/02-api-contract.md](../../docs/02-api-contract.md) §6；字段级定义见 [设计稿](design/阅读服务-后端设计稿.md) §2（含 §2.14 请求/响应示例）。

| 方法 | 路径 | 失败语义 |
|---|---|---|
| GET | `/articles` | 排序分 `recommended` / `newest`；srs 不可用 → `cache.degraded=true`，`new_word_rate` 取上界 1 |
| GET | `/articles/{uid}` | 404 / `40401` |
| GET | `/articles/{uid}/report` | 降级：`degraded`（生词率取上界）、`preview_degraded`（预览为空） |
| GET | `/articles/{uid}/new-word-rate` | 三项可解释计数；srs 不可用时 `degraded=true` + `rate=1` |
| GET | `/articles/{uid}/canvas` | 无画布返回 `canvas_version=0` 与空标注 |
| PUT | `/articles/{uid}/canvas` | `base_version` 过期 → 409 / `40901`，`data` 为服务端最新画布 |
| POST | `/articles/{uid}/lookup` | 词库未收录 → 200 + `found=false`（不 404）；word 不可用 → 502 |
| POST | `/articles/{uid}/notebook` | 部分失败：`added[]` + `failed[{word_id,code}]`，整体仍 200 |

信封、错误码、`request_id` 见设计稿 §2.12–§2.13；超时与限额见下面环境变量（下游 word 2s / srs 3s，各重试 1 次）。

## 环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `PORT` / `HOST` | `3003` / `0.0.0.0` | |
| `DATABASE_URL` | 必填 | `postgresql://svc_read:***@host:5432/svc_read` |
| `JWT_ISSUER` / `JWT_AUDIENCE` | `retain` / `retain-api` | 与 word-service 一致 |
| `AUTH_JWKS_URL` | 可空 | auth-service 的 `/.well-known/jwks.json`；**不配时所有受保护路由一律 401**（fail closed，服务仍能启动） |
| `WORD_SERVICE_URL` / `SRS_SERVICE_URL` | `http://127.0.0.1:3002` / `http://127.0.0.1:8003` | 内网地址 |
| `SERVICE_TOKEN` | 可空 | 调 word / srs 的 service token；与 `JWT_ISSUER` 同一把钥匙签发 |
| `SRS_INTERNAL_TOKEN` | 可空 | 过渡期同时发 `x-internal-token`（设计稿 §2.2 待定项） |
| `WORD_TIMEOUT_MS` / `SRS_TIMEOUT_MS` | `2000` / `3000` | 单次下游调用超时 |
| `READING_WPM` | `130` | 时长估算 |
| `RATE_CACHE_TTL_MS` | `60000` | states 视图缓存 |
| `DATABASE_POOL_MAX` / `DB_STATEMENT_TIMEOUT_MS` | `10` / `2000` | 单条 SQL 超时，避免慢查询拖住连接池 |
| `REQUEST_TIMEOUT_MS` | `5000` | Fastify 请求超时 |
| `RATE_LIMIT_RPS` / `CONCURRENCY_MAX` | `60` / `200` | 单实例令牌桶与并发上限；`0` = 关闭 |
| `LOG_LEVEL` | `info` | |

`src/config.ts` 校验：非法数字/超时直接退出（fail-fast）；`AUTH_JWKS_URL`、`SERVICE_TOKEN`、`SRS_INTERNAL_TOKEN` 可空，缺失时表现为「鉴权一律 401」或「不带内部头」，不会静默降级成假数据。

## 验证状态（2026-12-16）

- `npm run typecheck` ✅、`npm run build` ✅、`npm test` ✅ **73 passed | 6 skipped**（unit 42 + contract 31 + 真库用例 6，未设 `READ_TEST_DATABASE_URL` 时跳过）。
- 契约测试覆盖：401/403、404 信封、`healthz`/`readyz`、列表字段与 `level` 过滤、`has_canvas`、srs 降级、report 两种降级、画布 0→1→2 / 409 / 越界不落库、lookup 三种结果、notebook 部分失败。
- **真库验证已完成（一次性集群，不碰本机库）**：用 PG19 自带 `initdb` 在 `%TEMP%` 起临时集群，以 `svc_read` 回放 `db/baseline/05-svc_read.sql`（4 表建成），再跑列表 / 详情 / 画布 0→1→2 / 过期 `base_version` / `canvasArticleIds`，结果全部符合预期；集群已停、临时目录已删。
  - 同一套断言已固化为 `test/integration/repository.test.ts`：设 `READ_TEST_DATABASE_URL` 即跑（建一次性库 `read_it_test`、回放 baseline、跑完 `DROP DATABASE`），默认 `describe.skipIf` 跳过；本次实测 **6 passed**。
  - 仍需 owner 处理的遗留：本机真实 `svc_read` 库属主是 `postgres`，`svc_read` 角色对 `public` 没有 CREATE 权限（本机也无 postgres 超管口令）。修复后才能把 `DATABASE_URL` 指到真实库：
    ```sql
    ALTER DATABASE svc_read OWNER TO svc_read;   -- 以 postgres 执行
    ```
    ```bash
    psql -U svc_read -h 127.0.0.1 -d svc_read -f db/baseline/05-svc_read.sql
    ```
- 待下游就绪后的联调：word `internal/normalize`·`internal/batch` 的真实形状、srs `internal/states/batch` 的 `w_%08d` 转换与 60s 缓存窗口（见设计稿 §5 验收清单）。

## 已知限制

- P0 只做 8 条接口；`articles/import`（P1）与句子语法拆分（P2）未实现。
- `lookup` 的「收录」口径随 word-service 实现一并待定：目前按 `internal/normalize` 的 `matched[]` 判 `found`。
- `srs` 的 `last_result` 需要数字 1–4 映射到 `again/hard/good/easy`（word/srs 两侧都要确认一次，已发给对方）。
- 画布冲突按 `canvas_version` 判定，`updated_at` 仅记录；设计稿 §2.7 留了「按时间戳合并」的 P1 选项。

## 自有库

`svc_read`：`articles`、`user_article_canvases`、`reading_logs`、`sentence_parse_cache`。详见 [docs/03-db-schema.md](../../docs/03-db-schema.md) 与 [docs/15-v2-跨库改造.md](../../docs/15-v2-跨库改造.md)。

**关键设计**：`articles.body_json` 预切好段落→句子→词 token，画布标注的 `range` 引用 `para_idx + char_start/end`，不存像素坐标，跨设备缩放仍能定位原文。`user_article_canvases` 整列 JSON 覆盖写，用 `canvas_version` 乐观锁。

**约束**：加生词本只能调 srs 公开接口，绝不能直写 `learning_states`。

## 预置数据（2026-12-15）

- `svc_read.articles` 已灌入 **55 篇** Project Gutenberg 公版文章：Fifty Famous Stories Retold（50 篇，James Baldwin，PG #18442）+ The Happy Prince and Other Tales（5 篇，Oscar Wilde，PG #902）；4 级分布 14/14/14/13。
- `author` / `source_url` / `license` 三列记录署名、出处与许可（`public-domain-us`）；迁移见 `db/migrations/202612150930__read__add_article_attribution.sql`。
- `body_json` v1：`{version:1, paragraphs:[{sentences:[{text, tokens:[{text,start,end,lemma,word_uid}]}]}]}`，token 的 `start`/`end` 是句子内字符偏移（左闭右开）；`lemma_index` 以 `word_uid` 为键记录 `positions` 与 `count`（OOV 词不进入索引）。
- 生成：`seeds/build_read_articles.py` → `seeds/load_read_articles.sql`。

## P0 交付

- [x] 文章库 + 详情
- [x] 阅读前报告（生词率 + 生词预览）
- [x] 画布 GET/PUT（乐观锁、整包覆盖）
- [x] 划词查询
- [x] 生词本批量加入（部分失败不整体失败）
- [ ] 小屏浏览器降级为单页阅读 + 侧边批注（前端）
- [x] 单测 + 契约测试 + 一次性集群真库用例
- [ ] 真实库切换（等本机 `svc_read` 库属主修复）+ 与 word/srs 联调（等下游接口就绪）
