# word-service

词条内容、词关系、例句、词元归一。整个产品的内容基石。

## 技术栈

**TypeScript + Node.js**（已定，2026-12-15；2026-12-15 P0 已落地）：Node 24 + TypeScript 5.7 + Fastify 5 + zod 3。

- **数据访问**：直接用 `pg`（node-postgres）参数化 SQL + 手写行映射，**不引入 ORM**（本轮实现的取舍，见下「实现说明」）。
- **迁移**：P0 不加迁移，表结构沿用 `db/baseline/02-svc_word.sql`（`db/migrations/` 仍为空）。

- 选型理由：词条内容是嵌套 JSON（义项/词形/例句/关系），类型与接口契约能直接对应；与 read-service 同栈，降低 B 线维护成本。
- **鉴权**：作为资源服务统一验证 `auth-service` 签发的 access token；内部接口使用带 scope 的 service token。

## 职责
- 单词详情（拼写、音标、中英释义、词形变化、例句）
- 词关系网络（近义 / 反义 / 形近 / 派生 + 差异辨析）
- 词元归一：`running / runs / ran` → `run`（阅读算生词率的基础）
- 批量取词、搜索

## 不做
- 不决定学什么、不决定何时复习
- 不存任何用户级学习数据
- 不反向依赖 srs / read

## 目录索引（当前状态）

| 路径 | 职责 |
|---|---|
| `src/server.ts` | 入口：读配置 → 建 `pg.Pool` → `buildApp` → `listen`；SIGTERM/SIGINT 先 `app.close()` 再 `pool.end()` |
| `src/app.ts` | 装配 Fastify：错误处理器 → 统一信封、`request_id` 日志、鉴权 hook、限流、`/healthz`·`/readyz` |
| `src/config.ts` | 环境变量 zod 校验（启动即失败，不带着半截配置跑） |
| `src/cache.ts` | 进程内 TTL + LRU 缓存（详情/搜索/归一结果），无写路径所以不提供失效接口 |
| `src/http/errors.ts` | `AppError`、信封构造、Fastify 错误 → `20001`/`40401`/`42201`/`50000` 映射 |
| `src/http/auth.ts` | access token 校验：`AUTH_JWKS_URL`（在线 JWKS，5s 超时/失败 30s 不重试）→ `AUTH_JWKS`（JSON）→ `LOCAL_AUTH_SECRET`（HS256，仅本地） |
| `src/http/guards.ts` | 进程内限流（RPS）+ 在途请求上限，超限 `42900` |
| `src/http/routes/words.ts` | `GET /{id}`、`GET /search`：详情装配、词形回环、`root` 解析、关系分组、缓存 |
| `src/http/routes/internal.ts` | `internal/by-lemma/{lemma}`、`internal/normalize`、`internal/relations/{word_id}`、`internal/examples/{word_id}`、`internal/batch` |
| `src/query/repository.ts` | 行类型（`numeric`/`bigint` 在驱动里是 string）+ `WordRepository` 接口（9 个方法），路由只依赖它 |
| `src/query/pg-repository.ts` | `PgWordRepository`：`words` / `morphemes` / `word_examples` / `word_relations` 的参数化 SQL |
| `src/query/words.ts` | 详情与搜索的装配：候选 → 详情、`root` 解析、`forms` 过滤词元自身 |
| `src/query/relations.ts` | 关系行 → `synonyms` / `antonyms` / `lookalikes` 三桶，桶内按 `weight` 降序 |
| `src/query/examples.ts` | 例句行 → `by_sense` / `word_level`，每组最多 `EXAMPLES_PER_GROUP`=5 条 |
| `src/domain/forms.ts` | 词形归一（NFKC → 全角字母数字折半角 → 小写 → 去撇号 → 去首尾标点 → 压缩空白）、`formType()` 后缀规则、`compareCandidates()` 排序、`isAmbiguous()` |
| `src/domain/senses.ts` | `senses`/`forms` 的 zod 校验：`senses` 按 `no` 升序、`parseForms()` 滤掉 `lemma=true` 的那条、`parseTags()` 容错 |
| `src/domain/wordref.ts` | 生词标记的多义消歧：取带 `freq_rank` 的第一条 `matched`，拼 `word_uid#sense_no` |
| `test/unit/` | 纯函数单测（forms 11、cache 6、config 4、examples 4、relations 4、wordref 2） |
| `test/contract/` | 契约测试：真 Fastify `app.inject` + 内存仓库（`test/helpers/fake-repo.ts`），断言 §3/§4 字段与信封（words 13、internal 15） |
| `test/integration/` | 真库测试：读 `db/baseline/02-svc_word.sql` 在临时 schema 里建表灌样本，跑 `PgWordRepository`；未设 `WORD_TEST_DATABASE_URL` 时自动跳过 |
| `test/helpers/` | 测试夹具：`config.ts`（测试用配置）、`auth.ts`（签 token）、`fake-repo.ts`（内存仓库 + 样本词条） |

灌词脚本与预置数据见仓库根 `seeds/`；v2 入库口径以 [docs/14-数据库设计v2.md](../../docs/14-数据库设计v2.md) 与 [docs/16-数据装载决策.md](../../docs/16-数据装载决策.md) 为准。

## 运行与验证

```bash
npm install                 # 4 个运行依赖 + 4 个开发依赖
npm run typecheck           # src 与 test 两份 tsconfig
npm test                    # unit + contract（59 个用例，不连库，数秒）
npm run build               # 产出 dist/
npm start                   # = node dist/server.js，需 DATABASE_URL + 一个验签来源
```

真库用例（**必须**指向可建 schema 的库，脚本会在临时 schema 里回放 baseline 并自行清理）：

```bash
WORD_TEST_DATABASE_URL=postgresql://<user>@127.0.0.1:5432/<db> npx vitest run test/integration
```

PowerShell 下 `npm` 要用 `npm.cmd`（`npm.ps1` 被执行策略拦），且需把 Node 目录前置进 `PATH`。

环境变量（`src/config.ts` 全量、有默认值）：

| 变量 | 默认 | 说明 |
|---|---|---|
| `DATABASE_URL` | — | **必填**，缺失直接启动失败 |
| `PORT` / `HOST` | `3002` / `0.0.0.0` | 监听地址 |
| `AUTH_JWKS_URL` | — | auth-service 的 JWKS 地址；不配则所有受保护接口 401 |
| `JWT_ISSUER` / `JWT_AUDIENCE` | `retain` / `retain-api` | `jwtVerify` 的 iss/aud 校验 |
| `DATABASE_POOL_MAX` | `10` | pg pool 上限 |
| `DB_STATEMENT_TIMEOUT_MS` | `2000` | 单条语句超时（`statement_timeout`） |
| `REQUEST_TIMEOUT_MS` | `3000` | 单请求超时 |
| `CACHE_MAX` / `CACHE_TTL_S` | `2000` / `300` | 详情/搜索/归一的进程内缓存 |
| `RATE_LIMIT_RPS` / `CONCURRENCY_MAX` | `60` / `200` | 进程内限流与在途上限，`0` 关闭 |
| `LOG_LEVEL` | `info` | fastify 日志级别 |

## 实现说明（与设计稿的差异 / 落地细节）

设计稿：[词汇服务-后端设计稿](design/词汇服务-后端设计稿.md)（PR #51）。

1. **数据访问用 `pg` 而非 Kysely**：设计稿写「Kysely/drizzle 二选一」，本轮取最薄的一层——参数化 SQL 手写，行类型与仓库接口集中在 `src/query/repository.ts`。理由：读路径只有 9 条查询、无写路径，ORM 反而要把 `numeric`/`bigint` 的 string 形态再绕一层。
2. **`freq_rank` 直接来自 `words.freq_rank`（`integer`）**，不从 `freq_rank_text` 解析；库里的空串/null 已在装载时处理过。
3. **`root` 解析**：只有 `words.root_status='done'` 且 `root_id` 非空才返回 `root`（`morphemes` 一行 + `segments` 取 `words.root_segments`），否则 `root: null`——未切词完的词不编造词根。
4. **`forms` 只返回 `lemma=false` 的词形**（词元本身不进列表，过滤在 `parseForms()`），每项带 `type`（规则见 `formType()`）。
5. **`ambiguous`**：`isAmbiguous()` 按设计稿 §2.6 正文，前两名 `freq_band` 相同才算（§2.5.2 的 JSON 示例写 `true` 与正文冲突，以正文为准，契约测试有对应用例）。
6. **`internal/*` 的 data 形状**：`relations` / `examples` 返回分组对象本身（不裹 `word_id`），`normalize` 的 `best` 无 `freq_band`——与设计稿 §2.5.1/§2.5.3 一致。
7. **鉴权**：只做 JWKS（`jose` + `createRemoteJWKSet`，带 kid 轮转缓存，iss/aud 校验）；user token 只能打 `/words/{id}`、`/words/search`，service token 必须带 `word:internal:read` 才能打 `/words/internal/*`，两边互不通用（[02 §0.1](../../docs/02-api-contract.md)）。**没有** HS256 本地旁路。
8. **错误**：`AppError` 统一构造信封；zod 校验失败 → `42201`；未知异常 → `50000`（日志带 `request_id`，响应头不回传）。
9. **未做**：迁移脚本（沿用 `db/baseline`）、联调与部署、搜索相关度调优与多实例限流（设计稿 §2.6 归 P1/P2）。

## 接口
见 [docs/02-api-contract.md](../../docs/02-api-contract.md) 第 3 节。前缀 `/words`。

## 自有库
`svc_word`：`words`、`morphemes`、`word_examples`、`word_relations`。详见 [docs/14-数据库设计v2.md](../../docs/14-数据库设计v2.md)。

**核心索引**：`words.form_index`（GIN）—— 词形反查词条；一词形命中多个词时由上层消歧。

## P0 交付
- 预置词库已装载：17,178 词、8 本词书、71,434 例句、21,723 关系、3,713 词根（见 [docs/16](../../docs/16-数据装载决策.md)～19）
- ✅ `GET /words/{id}` 详情（含 `forms` 回环、`root`、关系分组）
- ✅ `GET /words/search`
- ✅ `internal/by-lemma`、`internal/normalize` 词元归一
- ✅ `internal/relations`、`internal/examples`、`internal/batch`
- ✅ 词形归一规则集中、关系分流、词元/义项引用（`wordref`）
- ⬜ 搜索相关度调优、`internal/batch` 分片（P1）
