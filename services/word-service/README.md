# word-service

词条内容、词关系、例句、词元归一。整个产品的内容基石。

## 技术栈

**TypeScript + Node.js**（已定，2026-12-15；2026-12-15 P0 已落地；2026-12-16 已部署）：Node.js >=22.11（开发机 Node 24，B 机 Node 22.24）+ TypeScript 5.7 + Fastify 5 + zod 3。

- **数据访问**：Kysely 0.27 query builder（表结构写进 `Database` 接口，只有 builder 表达不了的才用 `sql` 片段），连接与超时仍归 `pg.Pool`；**不引入 ORM**。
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
| `src/server.ts` | 入口：读配置 → `createPool` + `createDb` → `buildApp` → `listen`；SIGTERM/SIGINT 先 `app.close()` 再 `pool.end()` |
| `src/app.ts` | 装配 Fastify：错误处理器 → 统一信封、`request_id` 日志、鉴权 hook、限流、`/healthz`·`/readyz` |
| `src/config.ts` | 环境变量 zod 校验（启动即失败，不带着半截配置跑） |
| `src/cache.ts` | 进程内 TTL + LRU 缓存（详情/搜索/归一结果），无写路径所以不提供失效接口 |
| `src/http/errors.ts` | `AppError`、信封构造、Fastify 错误 → `10001`/`40401`/`90001` 等映射（错误码全表见 [API.md](API.md) §10） |
| `src/http/auth.ts` | access token 校验：只认 `AUTH_JWKS_URL`（`jose` 的 `createRemoteJWKSet` + `jwtVerify`，校验 EdDSA、iss/aud/exp/iat/jti/token_use），没有本地旁路；过期=20002 |
| `src/http/guards.ts` | 进程内限流（RPS）+ 在途请求上限，超限 `429` + `20005` |
| `src/http/routes/words.ts` | `GET /{id}`、`GET /search`：详情装配、词形回环、`root` 解析、关系分组、缓存 |
| `src/http/routes/internal.ts` | `internal/by-lemma/{lemma}`、`internal/normalize`、`internal/relations/{word_id}`、`internal/examples/{word_id}`、`internal/batch` |
| `src/query/repository.ts` | 行类型（`numeric`/`bigint` 在驱动里是 string）+ `WordRepository` 接口（9 个方法），路由只依赖它 |
| `src/query/db.ts` | Kysely 的 `Database` 表类型（`words`/`word_examples`/`word_relations`/`morphemes`）+ `createPool()` / `createDb()` |
| `src/query/kysely-repository.ts` | `KyselyWordRepository`：9 个方法全部用 Kysely builder（搜索 `unionAll` + `groupBy` 去重，关系两条查询 + JS 合并排序） |
| `src/query/words.ts` | 详情与搜索的装配：候选 → 详情、`root` 解析、`forms` 过滤词元自身 |
| `src/query/relations.ts` | 关系行 → `synonyms` / `antonyms` / `lookalikes` 三桶，桶内按 `weight` 降序 |
| `src/query/examples.ts` | 例句行 → `by_sense` / `word_level`，每组最多 `EXAMPLES_PER_GROUP`=5 条 |
| `src/domain/forms.ts` | 词形归一（NFKC → 全角字母数字折半角 → 小写 → 去撇号 → 去首尾标点 → 压缩空白）、`formType()` 后缀规则、`compareCandidates()` 排序、`isAmbiguous()` |
| `src/domain/senses.ts` | `senses`/`forms` 的 zod 校验：`senses` 按 `no` 升序、`parseForms()` 滤掉 `lemma=true` 的那条、`parseTags()` 容错 |
| `src/domain/wordref.ts` | 生词标记的多义消歧：取带 `freq_rank` 的第一条 `matched`，拼 `word_uid#sense_no` |
| `test/unit/` | 纯函数单测（forms 11、cache 6、config 4、examples 4、relations 4、wordref 2） |
| `test/contract/` | 契约测试：真 Fastify `app.inject` + 内存仓库（`test/helpers/fake-repo.ts`），断言 §3/§4 字段与信封（words 13、internal 15） |
| `test/integration/` | 真库测试：读 `db/baseline/02-svc_word.sql` 在临时 schema 里建表灌样本，跑 `KyselyWordRepository`；未设 `WORD_TEST_DATABASE_URL` 时自动跳过 |
| `test/helpers/` | 测试夹具：`config.ts`（测试用配置）、`auth.ts`（签 token）、`fake-repo.ts`（内存仓库 + 样本词条） |

灌词脚本与预置数据见仓库根 `seeds/`；v2 入库口径以 [docs/historyDesign/14-数据库设计v2.md](../../docs/historyDesign/14-数据库设计v2.md) 与 [docs/historyDesign/16-数据装载决策.md](../../docs/historyDesign/16-数据装载决策.md) 为准。

## 运行与验证

```bash
npm install                 # 5 个运行依赖 + 4 个开发依赖
npm run typecheck           # src 与 test 两份 tsconfig
npm test                    # unit + contract：59 passed / 8 skipped（67 个用例；未设 DB 时跳过真库）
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
| `JWT_ISSUER` / `JWT_AUDIENCE` | `auth-service` / `retain-the-word` | `jwtVerify` 的 iss/aud 校验（2026-12-16 已对齐 auth-service） |
| `DATABASE_POOL_MAX` | `10` | pg pool 上限 |
| `DB_STATEMENT_TIMEOUT_MS` | `2000` | 单条语句超时（`statement_timeout`） |
| `REQUEST_TIMEOUT_MS` | `3000` | 单请求超时 |
| `CACHE_MAX` / `CACHE_TTL_S` | `2000` / `300` | 详情/搜索/归一的进程内缓存 |
| `RATE_LIMIT_RPS` / `CONCURRENCY_MAX` | `60` / `200` | 进程内限流与在途上限，`0` 关闭 |
| `LOG_LEVEL` | `info` | fastify 日志级别 |

## 实现说明（与设计稿的差异 / 落地细节）

设计稿：[词汇服务-后端设计稿](../../docs/historyDesign/services/word-service/design/词汇服务-后端设计稿.md)（PR #51）。

1. **数据访问用 Kysely builder（按 owner 评审意见，2026-12-15 改）**：`src/query/db.ts` 声明表类型，`src/query/kysely-repository.ts` 用 builder 拼装；只发 SELECT，没有写路径。`numeric`/`bigint` 在驱动里仍是 string（`repository.ts` 的行类型照实写），`jsonb` 走 `unknown` 再由 zod 校验。两处例外：搜索的三级匹配用 `unionAll()`，关系用 forward/backward 两条查询在 JS 里合并排序（`word_relations` 对 lookalike 只存一条，反向也要查）。
2. **`freq_rank` 直接来自 `words.freq_rank`（`integer`）**，不从 `freq_rank_text` 解析；库里的空串/null 已在装载时处理过。
3. **`root` 解析**：只有 `words.root_status='done'` 且 `root_id` 非空才返回 `root`（`morphemes` 一行 + `segments` 取 `words.root_segments`），否则 `root: null`——未切词完的词不编造词根。
4. **`forms` 只返回 `lemma=false` 的词形**（词元本身不进列表，过滤在 `parseForms()`），每项带 `type`（规则见 `formType()`）。
5. **`ambiguous`**：`isAmbiguous()` 按设计稿 §2.6 正文，前两名 `freq_band` 相同才算 `true`；设计稿 §2.5.2 的 JSON 示例（原写 `true`）已按正文修正为 `false`，契约测试锁定该口径。
6. **`internal/*` 的 data 形状**：`relations` / `examples` 返回分组对象本身（不裹 `word_id`），`normalize` 的 `best` 无 `freq_band`——与设计稿 §2.5.1/§2.5.3 一致。 `internal/batch` 为支撑 srs 分层抽词，在 WordRef 外附加 `freq_band` / `freq_rank`（可空，向后兼容的加字段）。
7. **鉴权**：只做 JWKS（`jose` + `createRemoteJWKSet`，带 kid 轮转缓存；EdDSA + iss/aud/exp/iat/jti/token_use 校验，过期 401/20002）；user token 只能打 `/words/{id}`、`/words/search`，service token 必须带 `word:internal:read` 才能打 `/words/internal/*`，两边互不通用（[02 §0.1](../../docs/core/02-api-contract.md)）。**没有** HS256 本地旁路，也不接受旧身份头。
8. **错误**：`AppError` 统一构造信封；zod 校验失败 → `42201`；未知异常 → `50000`（日志带 `request_id`，响应头不回传）。
9. **未做**：迁移脚本（沿用 `db/baseline`）、搜索相关度调优与多实例限流（设计稿 §2.6 归 P1/P2）。联调与部署已于 2026-12-16 完成，见下节。

## 接口

**调用方从这里开始：[API.md](API.md)** —— 每个接口的路径、鉴权、请求参数、响应示例、错误码、curl 片段，以及「谁该用哪个接口」的速查表。

跨服务字段的权威口径见 [docs/core/02-api-contract.md](../../docs/core/02-api-contract.md) 第 3 节（两者冲突时以契约为准）。

## 统一学习流程 v3 的只读流量（2026-12-19，代码未改）

- 前端单词详细页复用现有 `GET /words/{word_id}` 的 `WordDetail`（音标、义项、例句、词形、词根、近义/反义/形近等）；`srs-service` 不代取详情，没有新增字段或接口。
- `GET /srs/quick-known` 经现有 service token `POST /words/internal/batch` 批量补 `WordRef`（`word_id,lemma,phonetic_uk,phonetic_us,pos,gloss_zh`，既有 `freq_band/freq_rank` 可附带）；word-service 不可达时 srs 返回 503/90002，查不到的单词为 `word:null`。
- 本流程不改 word-service、DB、scope 或部署，只会增加只读详情与内部批量取词流量；实现与影响面见 [docs/design/26](../../docs/design/26-统一学习流程设计稿.md)。

## 自有库
`svc_word`：`words`、`morphemes`、`word_examples`、`word_relations`。详见 [docs/historyDesign/14-数据库设计v2.md](../../docs/historyDesign/14-数据库设计v2.md)。

**核心索引**：`words.form_index`（GIN）—— 词形反查词条；一词形命中多个词时由上层消歧。

## B 机部署（2026-12-16 已执行）

- 从本分支 `dist/` 部署（构建 `npm run build`）；二进制入口 `/opt/node22/bin/node /opt/word-service/dist/server.js`，systemd `word-service.service`，专用 `word-service` 账户，工作目录 `/opt/word-service`。
- 环境 `/etc/word-service/word-service.env`（root:root 0600，模板见 [deploy/word-service.env.example](deploy/word-service.env.example)）：svc_word DSN、`AUTH_JWKS_URL=http://127.0.0.1:8001/auth/.well-known/jwks.json`、`JWT_ISSUER=auth-service`、`JWT_AUDIENCE=retain-the-word`、`PORT=3002`、`HOST=127.0.0.1`。
- 监听只绑回环 `127.0.0.1:3002`；网关 `/words/*` → 3002，`/words/internal/*` 与 `/words/healthz`、`/words/readyz` 由网关 403/30001。`word-service.service` 与网关 unit 均已纳入 `After/Wants`。
- 上线验证：`/words/healthz`、`/words/readyz`（db=up）直接 200；无 token 经网关 401/20001；真实用户 token 搜索 200；srs 经 service token 的 `batch` 抽词与 read 的 normalize 归一/批量取词均已在真实链路使用。word 停机时 gateway 502、srs 已到期复习仍可提交；重启后恢复。验收与限制见 [docs/core/05 §1.9](https://github.com/Taler97/retain-the-word/blob/cf8224d0c2447faf5354a6f0fc1cde70eb62062a/docs/05-progress.md#19-wordreadtrain-上线与四服务真实链路验收2026-12-16)。
## P0 交付
- 预置词库已装载：17,178 词、8 本词书、71,434 例句、21,723 关系、3,713 词根（见 [docs/historyDesign/16](../../docs/historyDesign/16-数据装载决策.md)～19）
- ✅ `GET /words/{id}` 详情（含 `forms` 回环、`root`、关系分组）
- ✅ `GET /words/search`
- ✅ `internal/by-lemma`、`internal/normalize` 词元归一
- ✅ `internal/relations`、`internal/examples`、`internal/batch`
- ✅ 词形归一规则集中、关系分流、词元/义项引用（`wordref`）
- ⬜ 搜索相关度调优、`internal/batch` 分片（P1）