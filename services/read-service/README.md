# read-service

文章库、阅读前分析、画布标注、生词率计算、L2 语法拆分。

## 技术栈

**TypeScript + Node.js**（2026-12-15 定，2026-12-16 落地）：Node.js 22（`engines >=22.11`）+ TypeScript 5.7 + Fastify 5 + zod 3 + Kysely 0.27（driver `pg`）+ vitest 2。

- 选型理由：文章 `body_json`、画布标注与视图状态是整块 JSON 文档，配合乐观锁并编排 word / srs 调用；TypeScript 对 JSON 形状与下游接口的表达最自然，也便于与前端共享类型。
- **鉴权**：作为资源服务校验 auth-service 签发的 EdDSA access token（远端 JWKS；校验 iss/aud/exp/iat/jti/token_use，user sub 只能是正纯数字，过期 401/20002、无效 401/20001）。调用 word / srs states 时用 auth-service 的 client-credentials 换 service token（ServiceTokenProvider 缓存、合并并发刷新）。生词本 add 已按批准的 [srs 生词本设计稿](../../docs/historyDesign/services/srs-service/design/srs-notebook-设计稿.md) §2.4–§2.5 改为 `ServiceTokenProvider.getToken()` 调 internal `/srs/internal/notebook/add`，只给 read-service 增 `srs:notebook:write`，不再透传用户 Authorization。
- SQL 全部走 Kysely builder；语法拆分新增的 `grammar_parse_cache` / `user_article_grammar_items` 已由
  [migration](../../db/migrations/202612172010__read__grammar_layers.sql) 同步到 baseline，并在临时库回放验证。

## 职责

- 文章库（内置分级 + P1 用户导入）
- 阅读前报告：总词数、生词率徽章、生词预览、一键加生词本
- 生词率计算（词元去重口径）：调 word 归一 + 调 srs 查学习状态
- 画布阅读器：标注工具集（高亮/下划线/圈选/便签/连线/画笔）、缩放平移、自动保存、隐藏标注
- 划词查询
- P2：LLM 语法拆分（整句 / 整段选区，强制 JSON 输出）
- P1：句子/短语翻译

## 不做

- 不生产或修改词条（复用 word-service）
- 不影响复习调度、不存 FSRS 数据
- **绝对不能**直接写 srs 的表——加生词本只调 `srs-service` 内部接口（service token，见 [srs 生词本设计稿](../../docs/historyDesign/services/srs-service/design/srs-notebook-设计稿.md)）
- 不在本地实现 word 的归一逻辑与 srs 的生词判定（下游不可用时降级，不兜底）

## 目录索引

| 路径 | 职责 |
|---|---|
| `src/server.ts` | 进程入口：读取配置、建连接池与下游客户端、`listen`、优雅退出 |
| `src/app.ts` | 组装 Fastify：请求 ID / 超时 / 日志、并发与限流守卫、鉴权钩子、`/healthz`·`/readyz`、错误信封、挂路由 |
| `src/config.ts` | 环境变量解析与校验（数字/超时/开关），非法即启动失败 |
| `src/cache.ts` | 进程内 TTL + LRU 缓存（`max` / `ttlMs` 可注入时钟，便于单测） |
| `src/http/errors.ts` | 错误码表（与 word-service 一致）、统一信封 `{code,message,data}`、`toErrorResponse` |
| `src/http/auth.ts` | `TokenVerifier` 接口、`createJwksVerifier`（jose 远端 JWKS，EdDSA、iss/aud/exp/iat/jti/token_use、数字 sub）、`authHooks` / `requireUserId` / `requireService` |
| `src/http/guards.ts` | 全局并发上限与令牌桶限流（`acquire` / `release` / `RateLimiter`） |
| `src/http/routes/articles.ts` | 文章列表、详情 |
| `src/http/routes/reading.ts` | 阅读前报告、实时生词率、画布 GET/PUT、划词 lookup、生词本 notebook |
| `src/http/routes/grammar.ts` | 语法拆分整层 GET、按选区 POST 解析、单条 DELETE |
| `src/service/readings.ts` | 编排层：正文解析缓存、states 视图缓存、生词率计算、降级标记、画布快照 |
| `src/service/grammar.ts` | 语法编排：选区校验、共享缓存、模型调用与最多一次输出纠错、L2 事务写入、幂等删除 |
| `src/domain/body.ts` | 纯函数：`parseBody`、`distinctLemmas`、`countOccurrences`、`wordCount` |
| `src/domain/grammar.ts` | 纯函数：选区解析、hash、输出校验、封闭标签词表与整层投影 |
| `src/domain/grammar-version.ts` | 解析器版本 / prompt / schema / 模型绑定与静态 prompt |
| `src/domain/rate.ts` | 纯函数：生词率口径、可读性分级、舒适带、两种排序（推荐 / 最新） |
| `src/domain/canvas.ts` | 纯函数：标注 JSON v1 校验（range 越界、画笔最少两点、便签必须有字、条数与体积上限） |
| `src/domain/time.ts` | 整篇阅读时长估算（按 `READING_WPM`） |
| `src/query/db.ts` | 连接池与 Kysely 实例；`Database` 五张表的类型 |
| `src/query/repository.ts` | `ReadRepository` 接口（不暴露 SQL 方言） |
| `src/query/kysely-repository.ts` | Kysely 实现：列表/详情查询、`canvas_version` 乐观锁写入（撞唯一键按冲突处理） |
| `src/query/grammar-repository.ts` | Kysely 语法仓储：共享结果缓存、按用户×文章事务替换相交项、幂等删除 |
| `src/clients/word.ts` | `WordPort` + HTTP 实现：GET `/words/internal/normalize`（划词）、POST `/words/internal/batch`（预览取词，按 100 分块；service token，5xx/网络重试一次） |
| `src/clients/srs.ts` | `SrsPort` + HTTP 实现：`/srs/internal/states/batch`（service token，numeric user_id，按 2000 分块）、`/srs/internal/notebook/add`（service token，numeric `user_id`，`source: reading`，不再透传用户 Bearer） |
| `src/clients/grammar.ts` | 千问 OpenAI 兼容 Chat Completions 客户端，固定 `qwen3.8-flash`、`enable_thinking:false` 与 `response_format: {type:"json_object"}`，返回 content 原文，超时中止 |
| `test/unit/` | 生词率黄金用例 1–9、正文解析、标注校验，以及鉴权与下游 HTTP 客户端单测（`auth.test.ts`、`clients.test.ts`） |
| `test/contract/` | 应用级测试：鉴权、信封、8 条阅读接口及 3 条语法接口的成功/降级/错误路径（假 repo + 假下游，不连库）；`test/integration/` 可选真库测试 |
| [历史设计稿（已归档）](../../docs/historyDesign/services/read-service/design/阅读服务-后端设计稿.md) | 早期设计依据；仅用于追溯，当前口径见本 README、[docs/core/02](../../docs/core/02-api-contract.md) 与 [docs/core/05](../../docs/core/05-progress.md) |
| `db/`（仓库根） | 表结构在 `db/baseline/05-svc_read.sql`，本服务不新增迁移 |

## 接口

8 条 P0 接口与 3 条 P2 语法接口，前缀 `/read`。路径表见 [docs/core/02-api-contract.md](../../docs/core/02-api-contract.md) §6；字段级定义见该节（语法拆分见 §6.8）。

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
| GET | `/articles/{uid}/grammar` | 返回当前有效 L2 整层；旧版本 / 正文失配 / 损坏项只计入 `stale_item_count` |
| POST | `/articles/{uid}/grammar/parse` | 只接受整句 / 整段选区；共享缓存命中不调模型；JSON / 校验失败最多一次纠错；仍失败 → 502 / `90004`，不写 L2 |
| DELETE | `/articles/{uid}/grammar/items/{item_id}` | 只删当前用户该文章的项；不存在或属于他人也 200（幂等），不动 L1 与缓存 |

信封、错误码、`request_id` 见设计稿 §2.12–§2.13；超时与限额见下面环境变量（下游 word 2s / srs 3s，各重试 1 次）。

## 环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `PORT` / `HOST` | `3003` / `0.0.0.0` | B 机显式设 `HOST=127.0.0.1`，只监听回环 |
| `DATABASE_URL` | 必填 | `postgresql://svc_read:***@127.0.0.1:5432/svc_read` |
| `AUTH_JWKS_URL` | 可空 | auth-service 的 JWKS；不配时所有受保护路由一律 401（fail closed，进程仍可启动） |
| `JWT_ISSUER` / `JWT_AUDIENCE` | `auth-service` / `retain-the-word` | `jwtVerify` 的 iss/aud 校验（2026-12-16 已对齐） |
| `WORD_SERVICE_URL` / `SRS_SERVICE_URL` | `http://127.0.0.1:3002` / `http://127.0.0.1:8003` | 内网地址 |
| `AUTH_SERVICE_URL` | `http://127.0.0.1:8001` | client-credentials 换 service token |
| `SERVICE_CLIENT_ID` / `SERVICE_CLIENT_SECRET` | 可空 | read-service 的 auth client；production 必须配（当前 scopes `word:internal:read,srs:states:read,srs:notebook:write`（2026-12-16 仅给 read-service 增最后一项；stats-service 没有该项）。旧静态 `SERVICE_TOKEN` / `SRS_INTERNAL_TOKEN` 已移除 |
| `WORD_TIMEOUT_MS` / `SRS_TIMEOUT_MS` | `2000` / `3000` | 单次下游调用超时 |
| `READING_WPM` | `130` | 时长估算 |
| `RATE_CACHE_TTL_MS` | `60000` | states 视图缓存 |
| `DATABASE_POOL_MAX` / `DB_STATEMENT_TIMEOUT_MS` | `10` / `2000` | 单条 SQL 超时，避免慢查询拖住连接池 |
| `REQUEST_TIMEOUT_MS` | `5000` | Fastify 请求超时 |
| `RATE_LIMIT_RPS` / `CONCURRENCY_MAX` | `60` / `200` | 单实例令牌桶与并发上限；`0` = 关闭 |
| `GRAMMAR_LLM_BASE_URL` | `https://cn-beijing.maas.qianwenaiapi.com/compatible-mode/v1` | 千问 AI 平台北京 OpenAI 兼容 Chat Completions 基址；生产可指向受控上游 |
| `GRAMMAR_LLM_API_KEY` | 可空 | LLM API key；未配时语法解析失败为 502 / `90004`（其余阅读接口可用） |
| `GRAMMAR_LLM_TIMEOUT_MS` | `20000` | 一次 parse 的 LLM 调用总预算（100–23000ms，最多两次调用共享同一 deadline）；parse 解析上限 25s（路由内局部 AbortController），网关 `/read/` 超时保持 30s |
| `LOG_LEVEL` | `info` | |

`src/config.ts` 对非法数字/超时 fail-fast；缺 `AUTH_JWKS_URL` 表现为受保护路由 401；缺 client 凭据时无法换 service token，相关下游调用报错（不伪造数据）。

## 验证状态（2026-12-21）

- **2026-12-22 语法结构 grammar-v3 后端**：`GRAMMAR_PARSER` 为 `grammar-v3 / prompt-v3 / schema-v2 / qwen3.8-flash`。模型根对象改为 `{translation_zh, structure}`；`structure` 含按阅读顺序的 `trunk`、`predicates` 和 `modifiers`。每个 modifier 有 `tag`、一层 `attach_to`（必须完全落在一个 trunk span 内；不支持嵌套挂载），状语从句可带 9 值 `logic` 或省略。校验覆盖数组/修饰互不重叠、谓语被包含、词元边界、全部英文词元被主干或 modifier 覆盖、严格字段集与 200 项上限，并按阅读顺序规范化。旧 labels 形状拒收，非法结果继续走「最多一次纠错 → 502 / 90004、不落库」；旧 v2 行靠 parser_version 淘汰、只计 stale，无需 DDL 或数据迁移。`typecheck`、`build` 通过；`test/unit/grammar.test.ts` 20 passed、`test/contract/grammar.test.ts` 20 passed；全量 `npm test` 无真库 **145 passed / 12 skipped**，临时 PostgreSQL 真库（baseline 回放，结束即删）**14 files / 157 passed**。未部署，未调用真实模型。
- **2026-12-21 语法解析 Qwen3.8-Flash（grammar-v2）**：`GrammarGenerator` 改 messages 入参并返回 content 原文；首次请求带词元下标与可用边界、`enable_thinking:false`；仅 JSON 解析 / 输出校验失败时最多追加一次纠错，两次共享 20s deadline。`typecheck` 通过；无真库 **139 passed / 12 skipped**；设置 `READ_TEST_DATABASE_URL` 指向一次性 PostgreSQL 19 临时库（baseline 回放，结束即删）时 **14 files / 151 passed**。2026-12-21 已部署 B 机，并通过真实 Qwen 解析验收（9/9 样本通过，其中 2 条经纠错；第二次 9/9 命中缓存；临时用户已清理）。
- **2026-12-20 语法 parse 的 LLM 调用链（mock）**：新增 [grammar-llm-mock.test.ts](test/integration/grammar-llm-mock.test.ts)，以本地 `node:http` mock Chat Completions，把真实 Fastify / GrammarService / HttpGrammarGenerator / Kysely 以及（设 `READ_TEST_DATABASE_URL` 时）临时 PostgreSQL 的缓存与 L2 串起来。覆盖成功 parse / 缓存命中 / GET 回读 / DELETE 后再 parse，以及非 JSON、非法输出、上游 500、超时、缺 key 的 502/90004 且不写库。设真库变量时全套 **143 passed（14 files）**，不设时 **132 passed / 11 skipped**；`npm run typecheck` 通过。另用 `a_000051`《The Happy Prince》第 1 段第 1 句（248 字符）做一次性真浏览器端到端补验（mock Chat Completions → 真 Fastify / 临时 PostgreSQL → Vite → Chromium）：翻译卡与 24 个标签、L2 overlay 渲染，点「宾语从句」仅该标签高亮，刷新后回读保留且 LLM 仍只 1 次。该补验发现 Fastify 5.12.x 的 `request.signal` 会在正常请求体读完后误 abort；parse 路由已改用自己的 response close signal 与 25s 超时定时器，并补 2 条真实 HTTP 生命周期回归测试（正常延迟响应仍 200；客户端断开 signal abort 且不写库）。**不调用真实 DeepSeek**（B 机仍无 key），真实解析待配置后再验。
- **2026-12-17 语法拆分**：`vitest` **113 passed / 6 skipped（共 119）**，unit + contract 全过、无真库环境变量时
  integration 仍跳过；`typecheck` 与 `build` 通过。新增领域测试 11、LLM 客户端 2、HTTP 契约 14；强制 JSON
  请求体、共享缓存、输出校验与超时均以假客户端验证，**当时尚未调用真实 LLM 或上线**。
- `npm run typecheck` ✅、`npm run build` ✅、`npm test` ✅ **86 passed | 6 skipped（共 92）**；unit + contract 全过，未设真库环境变量时 integration 跳过。
- 新增 `test/unit/auth.test.ts`（数字 sub、EdDSA claims、过期 20002）与 `test/unit/clients.test.ts`（service-token 缓存/并发合并、word normalize GET·batch POST 与一次重试、srs numeric user_id、notebook 已改 service token 调 internal（不再透传用户 Bearer）、下游失败 502 映射）。
- **B 机上线验收（2026-12-16）**：read-service 以 127.0.0.1:3003 运行（旧 8010 已替换），网关 `/read/*` 可达、无 token 401/20001。真实用户 article a_000037：列表 55 篇、report、new-word-rate 均 200 且 degraded false；canvas PUT 0→1、旧 base 409/40901、GET 回读一致；lookup `{form:"once"}` 返回 found=true、matched 数组；word/srs states 真实调用成功。
- **生词本已复验（2026-12-16）**：早先全链路验收时 srs notebook 还是 501（`failed[]`，见 [docs/core/05 §1.9](https://github.com/Taler97/retain-the-word/blob/cf8224d0c2447faf5354a6f0fc1cde70eb62062a/docs/05-progress.md#19-wordreadtrain-上线与四服务真实链路验收2026-12-16)）。owner 批准设计后，srs 建表并实现 4 条路由、read 改内部 service-token add；真实网关 `POST /read/articles/a_000037/notebook` 已返回 `added:["w_00000545"]`、`failed:[]`、`succeeded:1`，GET `/srs/notebook?source=reading` 可读到，整套断言 69/69 通过，见 [docs/core/05 §1.13](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#113-srs-service-生词本实现上线与真实数据验收2026-12-16)。按 D2/D6，生词本不会创建学习记录或进入复习队列。

## 已知限制

- `articles/import`（P1）与整层句子/短语翻译未实现；语法拆分（grammar-v2）只接受同段整句或整段，不支持任意连续两句或跨段。
- 语法缓存按 `(text_hash, parser_version)` 全局复用、无过期；L2 按用户 × 文章隔离，只存 L2，不自动收集/划线，也不影响 FSRS。
- `lookup` 以 word-service `/words/internal/normalize` 判 `found`；`matched` 是数组、`ambiguous` 是布尔；未收录返回 200 + `found=false`。
- `srs` states 返回 `word_id` 与 `last_result`（v2 字符串）；word/srs 失败按设计映射/降级，不本地兜底。
- **生词本边界**：已实现并上线，read 用内部 service token 调 `/srs/internal/notebook/add`，公开/内部 4 路由不再 501；但按已批准设计 D2/D6，只做收藏，不创建 `user_words` / `review_records` / `daily_draws`，不调用 train、不自动进入次日复习队列。原始 P0 判定第 2 条的后半段仍未单独验收。
- 画布冲突按 `canvas_version` 判定，`updated_at` 仅记录；设计稿 §2.7 留了「按时间戳合并」的 P1 选项。

## 自有库

`svc_read`：`articles`、`user_article_canvases`、`reading_logs`、`grammar_parse_cache`、`user_article_grammar_items`。详见 [docs/core/03-db-schema.md](../../docs/core/03-db-schema.md) 与 [docs/historyDesign/15-v2-跨库改造.md](../../docs/historyDesign/15-v2-跨库改造.md)。

**关键设计**：`articles.body_json` 预切好段落→句子→词 token，画布标注的 `range` 引用 `para_idx + char_start/end`，不存像素坐标，跨设备缩放仍能定位原文。`user_article_canvases` 整列 JSON 覆盖写，用 `canvas_version` 乐观锁。

语法拆分（L2）的 anchor 引用正文坐标，`grammar_parse_cache` 是跨用户文本级缓存，`user_article_grammar_items` 存每用户结果。POST 用用户×文章 advisory transaction lock 串行化，并删除所有与新区间相交的旧项后插入；DELETE 不改变 `canvas_version`。

**约束**：加生词本只能调 srs-service 内部接口 `/srs/internal/notebook/add`（service token + `srs:notebook:write`，见 [srs 生词本设计稿](../../docs/historyDesign/services/srs-service/design/srs-notebook-设计稿.md)），绝不能直写 srs 的表。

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
- [x] 生词本批量加入（read 侧部分失败语义保持；已改 service-token 内部 add，真实网关复验通过，见 [docs/core/05 §1.13](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#113-srs-service-生词本实现上线与真实数据验收2026-12-16)；D2/D6 不进入复习队列）
- [x] 语法拆分：共享缓存、强制 JSON 输出的 LLM 调用、按选区替换 L2、幂等删除与旧层淘汰
- [ ] 小屏浏览器降级为单页阅读 + 侧边批注（前端）
- [x] 单测 + 契约测试 + 可选真库用例
- [x] 真实库 / word / srs 联调（B 机 2026-12-16；生词本已实现并通过 §1.13 复验）
