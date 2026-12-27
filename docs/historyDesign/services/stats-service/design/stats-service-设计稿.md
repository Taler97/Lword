# stats-service 设计稿：只读统计与契约对齐

> 状态：**已实现并部署**（2026-12-16；作者 lead；设计稿由 PR #63 合入，随后按稿另起实现 PR）。本设计阶段的文档 PR 未写实现、migration 或基线；实现、部署与真实验收记录见 [进度看板 §1.10](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#110-stats-service-p0-实现上线与真实数据验收2026-12-16) 与 [服务 README](../../../../../services/stats-service/README.md)。
> 以下 §0–§5 是设计依据与实施边界。文中「当前事实／待评审／未实现／未来」是设计时点（基线 `0875a00`）的叙述；后续以本状态和 §1.10 为准。
>
> 依据：[API 契约](../../../../core/02-api-contract.md)、[数据库 schema](../../../../core/03-db-schema.md)、[进度看板](../../../../core/05-progress.md)、[PRD](../../../../core/00-PRD.md)、[SRS 决策与接口增补](../../../08-srs-决策与接口增补.md)、[v2 跨库改造](../../../15-v2-跨库改造.md)、[服务 README](../../../../../services/stats-service/README.md)、[SRS API](../../../../../services/srs-service/API.md)。

## 0. 元信息

| 项 | 值 |
|---|---|
| 主题 | stats-service P0 只读聚合：API 字段、指标口径、数据源与库边界 |
| 作者 | lead |
| 日期 | 2026-12-16 |
| 范围 | 单服务 `stats-service`；只读调用 `srs-service` 现有内部接口 |
| 状态 | 已实现并部署（设计稿已合并；实现 2026-12-16） |
| 依据基线 | 设计时点 `origin/main` `0875a00`；实现起点 `origin/main` `7ea791b`（PR #63 合并）。`svc_stats` 现存 `daily_snapshots` 1 张空表 |

## RFC 摘要

1. **问题**：`stats-service` 目前只有 README，没有代码和设计稿。`docs/02` §7 只列了 5 个路径，没有请求、响应、null 语义、时区、错误和阶段；`docs/03` §6 的 `daily_snapshots` 有 3 个没有数据源的字段、没有时区键，无法支撑现有契约。直接按字段名实现会造出「0 分钟」「0 篇阅读」「正确率」口径各自一套的结果。
2. **P0 方案**：`/stats/today` 与 `/stats/learning/curve` 从 SRS 现有 `reviews/export` 和 `states/batch` 实时聚合，按 `X-User-TZ`（缺省/非法回落 `STATS_DEFAULT_TZ`，默认 `Asia/Shanghai`）划本地日界。指标只使用 SRS 能证明的 `review_records` / `user_words` 字段。P0 不读写 `daily_snapshots`，不保存原始记录，不改任何服务的库。
3. **P1 / 阻塞**：`/review/forecast` 的口径和字段在 §2.5 冻结，但从 7 个本地日期 bucket 的当前到期状态实时算，不建表、不落快照；`/reading` 因 read 不写 `reading_logs` 且无内部聚合接口而⛔阻塞，`/model/effect` P2 因没有 `degraded` 标识和可用个性化模型而⛔阻塞。阻塞接口不注册路由，不返回空壳或全 0。
4. **影响**：新增本设计稿，补充 `docs/02` §7 的字段级契约和 `docs/03` §6 的库边界说明；P0 无 DDL、无 migration、无 baseline 改动。不改 SRS/read/train 现有接口。
5. **回滚**：本 PR revert 即可；未来 P0 实现无状态、不动数据，回退部署即可，无回滚 SQL。
6. **验收**：先验本 PR 链接与契约一致；实现阶段按 §5 的边界用例（首次学习/复习分母、本地日界与 DST、空数据 null、7 天 forecast、SRS 失败不降级为 0、表行数不变）自动化测试，不拿 mock 0 当通过。

## 1. 要解决什么问题

### 1.1 设计时点事实（2026-12-16 设计阶段）

| 项 | 现状 | 后果 |
|---|---|---|
| 代码 | 设计时点 `services/stats-service` 只有 [README](../../../../../services/stats-service/README.md)，未开工；2026-12-16 已实现并部署 P0（[§1.10](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#110-stats-service-p0-实现上线与真实数据验收2026-12-16)） | 设计时点没有可替换的现有口径 |
| API | [docs/02 §7](../../../../core/02-api-contract.md) 只有路径表，没有字段；`/today` 是 P0 最低清单唯一统计项 | 路径能写进客户端，具体 JSON 无法联调 |
| DB | [06-svc_stats.sql](../../../../../db/baseline/06-svc_stats.sql) 只有 `daily_snapshots`，B 机 `svc_stats` 0 行；`review_forecast`/`model_effect_comparison` 只有标题，从未建表 | 不能假定有现成可读表 |
| 上游 | SRS 已部署，`reviews/export` 与 `states/batch` 可用；`states/{user_id}` 是 deprecated | 只能用非废弃内部接口取数 |
| 上游缺口 | `review_records` 没有 `degraded` 列；任何服务都没有真实学习时长/阅读行为数据。read 的 `reading_logs` 表存在但未写，也无内部聚合接口 | 不能把不存在的观测值说成 0 |

### 1.2 必须先收口的冲突

1. README/`daily_snapshots` 列了 `study_minutes`、`reading_count`、`avg_new_word_rate`，但没有计时、阅读记录或可用的内部阅读接口；`correct_rate` 也没有说明包含首次自评还是只算复习。
2. `daily_snapshots` 唯一键是 `(user_id, snapshot_date)`，没有时区。SRS 用 `X-User-TZ` 划本地日界且不存用户时区；同一用户在另一个时区查历史快照会拿到错误日桶，不能假装这张表能直接 P0 缓存。
3. `daily_snapshots` 只有 `created_at`，没有 `updated_at`；统计是持续变化的投影，无法从表上看出何时重算。
4. `docs/15` 把 stats 的 `user_id` 说成与 `svc_user.users.id` 一致；v2 的 `svc_user.users` 已在 PR #60 删除。统计的用户键只能来自已验证 access token 的数字 `sub`（auth 账户 id）。
5. 文档中的「记忆保持率」「完成度」「查词→生词本转化率」没有公式和来源。本稿不把它们塞进 P0 字段。

## 2. 方案

### 2.1 总体结构、边界和公共约定

- stats 是**只读派生视图**：只接收用户 GET；不触发复习/抽词/调度，不写任何业务服务的库，不存原始复习、词条或阅读记录。
- **P0 不写 `svc_stats`**：本阶段所有数据现算，不读不写 `daily_snapshots`。自有库连接只用于 `/readyz` 的 `SELECT 1`；故障返回 503 + 90002。没有定时任务。
- **用户身份**只来自 `Authorization: Bearer <user access token>` 验签后的数字 `sub`，不接受 `X-User-Id`、query/body 的 `user_id`、query 的 timezone。`token_use` 必须是 `user`；访问 token 无效/缺失 401 + 20001，过期 401 + 20002。验签与 [auth-service 契约](../../../../../services/auth-service/API.md) 一致。
- **时区**：`X-User-TZ` 为可选 IANA 名称，缺失或非法时回落 `STATS_DEFAULT_TZ`（默认 `Asia/Shanghai`），与 SRS 的回落一致。响应返回解析后的 `timezone`，客户端不应自行猜。所有 `date/from/to` 都是该时区的本地日期；把本地零点用 IANA 时区换算成 UTC 再与 UTC 存储的 `reviewed_at`/`next_review_at` 比较，不用固定 +8，也不假设一天总长 24 小时。
- **无静默降级**：SRS 超时、非 2xx、payload 不符合契约时 502 + `90003`，不得返回空数组、0 或旧快照的数。真实的空数据才返回 0/`correct_rate:null`。
- **不重算上游规则**：掌握度直接读取 SRS `states/batch` 返回的 `mastery`，不在 stats 再写一遍 `DeriveMastery` 阈值；连续天数按 §2.2 的 SRS 同口径从 review 记录计算。
- **时间输出**统一 UTC RFC3339 毫秒 `...Z`；`computed_at` 是本次计算的 UTC 时刻。日桶字段 `date/from/to` 是本地 `YYYY-MM-DD`。

### 2.2 P0 指标口径（`/today` 与 `/learning/curve` 共用）

设解析后的用户时区为 T，`computed_at` 决定「今天」；某本地日期 d 的窗口是 T 时区 d 00:00（含）到 d+1 00:00（不含），按 UTC 比较 SRS 的 `reviewed_at`。

| 指标 | 定义（输入只能是 SRS `reviews/export` 的记录） | 空集 |
|---|---|---|
| `new_learned` | 该窗口内 `state_before == null` 的 review 记录覆盖的不同 `word_id` 数（首次学习评分；按词去重） | 0 |
| `reviewed_count` | 该窗口内 `state_before != null` 的 review 记录数（每条提交算一次，不是不同词数；包含 hint_level 非 none 和评分 again 的提交） | 0 |
| `correct_rate` | `reviewed_count > 0` 时，`rating ∈ {hard, good, easy}` 的记录数 / `reviewed_count`，四舍五入（ROUND_HALF_UP）到 4 位小数，例如 2/3 → `0.6667`；实现用十进制精确算，不用二进制 float 比较边界。`again` 是失败，首次学习评分不进分子分母 | `null` |
| `streak_days` | 与 SRS `/srs/streak` 的 `current` 同口径：把记录按 T 时分到日；若今天有记录，从今天往前数连续活跃日；否则若昨天有记录，从昨天往前数；两者都无则 0。首次评分也算活跃；skip 不产生 review 记录 | 0 |
| `mastered_count` | 当前 `states/batch` 中 `mastery == "mastered"` 的状态数（全部已学词，不是某天窗口） | 0 |

补充：

- `new_learned` 表示「第一次进入学习」；`reviewed_count` **不含**首次自评。两个数可以同一天都有值，互不挪用。
- `correct_rate` 代表**复习提交的召回正确率**，不是「记忆保持率」的同义词；空复习日必须是 `null`，不能写成 0 或 100%。
- 降级时 SRS 仍写一条 review（`scheduled_days == interval_before`），但 export 没有 `degraded` 字段，无法可靠剔除。P0 对这类记录照常计数，并在 design 中承认这一限制；不得用 `interval_after==interval_before` 猜（首次/ again 本来也可能相等）。要给模型效果净样本需上游先补标识（§2.6）。
- `hint_level` 不参与正确率过滤，`rating` 本身就是评分结果。
- 不提供 `study_minutes`、`completion`、`memory_retention`、`reading_count`、`avg_new_word_rate`：无来源或无定义（§3.1）。字段缺口不能被 0 填充。

### 2.3 P0 API：`GET /stats/today`

- 请求：无 query；仅通用用户鉴权与可选 `X-User-TZ`。`today` 是 `computed_at` 在 T 的日期，不接受客户端指定日期。
- 成功：`200 {code:0,message:"ok",data:...}`，`data` 如下。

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

| 字段 | 类型 | 含义 |
|---|---|---|
| `date` | string | 这次响应对应的本地日期 `YYYY-MM-DD` |
| `timezone` | string | 解析后 IANA 时区名字 |
| `new_learned` | integer ≥ 0 | §2.2 当日首次学习词数 |
| `reviewed_count` | integer ≥ 0 | §2.2 当日非首次复习提交数 |
| `correct_rate` | number ∈ [0,1] 或 null | §2.2；`reviewed_count == 0` 时为 null，4 位小数 |
| `streak_days` | integer ≥ 0 | §2.2 当前连续天数 |
| `mastered_count` | integer ≥ 0 | §2.2 当前已掌握词数（全历史当前状态，不随日期窗口变） |
| `computed_at` | string | 本次实时计算时刻，UTC RFC3339 毫秒 |

### 2.4 P0 API：`GET /stats/learning/curve`

Query：`days` 可选整数，默认 30，范围 1–365；非整数、0、负数、>365 或多余未知参数均为 400 + 10001。不传日期；`to` 是 `computed_at` 的本地日期，`from = to` 往前 `days-1` 天。

`data`（示例取 `days=2`；默认 30 时 `points` 有 30 项）：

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

- `points` 必须恰好有 `days` 个连续本地日期，含首尾，按日期升序；没有记录的日期也要填 0 / 0 / null。
- 每个 point 的四个日指标严格用 §2.2 的 `/today` 同口径；`from/to` 是本地日期。
- `mastery_distribution` 是 `computed_at` 时的**当前**状态，不按 `days` 回看历史，也不是每天 states 的总和。只统计 SRS `states/batch` 返回的已学词（`fsrs_state != null`）；`learning/familiar/mastered` 直接取响应 `mastery` 字符串，`unknown` 收 `mastery == null` 或未知值，`total` 是这几项之和。`new`/未学词没有状态行，不进分布，不能从词库总数凑数。
- `days` 只影响 points 的窗口；不会缩小 mastery_distribution 的范围。

#### 2.4.1 取数顺序（两条 P0 路由共用，不新增上游接口）

1. 从 request 的用户 token 得到数字 user_id，解析 T，取 `computed_at = now(UTC)`；以 `computed_at` 为统一上界，export 的 `until` 固定为这个 UTC 时刻（不等到次日零点）。
2. 用 stats 自己的 service token（client `stats-service`，scope `srs:reviews:export`）分页调 SRS `GET /srs/internal/reviews/export?user_id=<数字>&since=1970-01-01T00:00:00Z&until=<computed_at UTC>&page=...&page_size=1000`，直到收齐全部页。必须固定同一个 `until`，按 `reviewed_at ASC,id ASC` 的既有稳定排序，重复页不重复计入。不能把 user 端 token 转发给内部接口；也不能直连 `svc_srs`。
3. 从全历史记录取 `distinct word_id`（包括已学但今天没到期的），按 ≤2000 个一组用同一 service token（scope `srs:states:read`）调 `POST /srs/internal/states/batch`，传数字 `user_id` 和 `word_ids`；合并 `states`。不用已 deprecated 的 `GET /srs/internal/states/{user_id}`，也不自行拼 mastery/due 阈值。若某 word_id 不在响应或 payload 不合约，视上游响应不完整走 502 + 90003，不静默当作 unknown。
4. 按 T 的日界归桶（含 DST），只填窗口内 points；用导出记录计算 §2.2 的日指标/streak；用当前状态计算 mastery_distribution / mastered_count。

**一致性边界**：两步之间上游可能被用户同时写入；`computed_at` 是统一上界，export 固定 `until=computed_at`，但 states 是 batch 调用时的当前快照。响应不宣称跨服务事务或强一致，`computed_at` 标明生成时刻。P0 全历史分页是早期小数据量方案；后续若量级变大，应在 SRS 设计聚合/游标接口，而不是在 stats 直查库或偷偷缓存错误时区快照。

### 2.5 P1：`GET /stats/review/forecast`（本稿定字段，P0 不实现）

依赖已有状态数据，不需要新表或新上游接口；P1 时从同一套 `reviews/export` 的词集和 `states/batch` 的当前状态实时计算。请求无 query，用户鉴权与 `X-User-TZ` 同 §2.1。

- `buckets` 恰为 7 项，日期是 T 的今天到第 6 天（含首尾），升序；每项 `{date,due_count}`。
- `due_count`：当前已学词（states 行）`next_review_at` 落在该本地日窗口的数量。
- `overdue_count`：`next_review_at < 今天本地零点` 的数量，含昨天及更早；不重复进 buckets。今天是 `2026-12-16` 时，今天 00:00 至 23:59:59.999 仍算 today bucket，不算 overdue。
- `next_review_at == null` 的状态不计入任何项；不把 due 重复跨 bucket。窗口外（第 8 天及以后）不返回。
- P1 不存表、不建 `review_forecast` 表；若以后要缓存，需单独立项设计（时区键问题同 §3.1）。

```json
{ "timezone":"Asia/Shanghai", "today":"2026-12-16", "overdue_count":2,
  "buckets":[{"date":"2026-12-16","due_count":5},{"date":"2026-12-17","due_count":0},{"date":"2026-12-18","due_count":1},{"date":"2026-12-19","due_count":0},{"date":"2026-12-20","due_count":0},{"date":"2026-12-21","due_count":0},{"date":"2026-12-22","due_count":0}],
  "computed_at":"2026-12-16T12:20:00.000Z" }
```

### 2.6 P1/P2 阻塞：`/reading` 与 `/model/effect`

- `GET /stats/reading`：**⛔ 本次不实现，不定义可用字段、不注册路由**。`svc_read.reading_logs` 当前只有表定义，read-service 的 P0 不写它（P1 埋点），也没有 read 内部聚合接口和一个统计用 scope。文章列表里的 `estimated_minutes` 是按 `word_count / READING_WPM` 的预估（`src/domain/time.ts`），不是实际学习时长。待 read 先完成记录写入并出一个带 scope 的内部聚合契约，再单独设计需要哪些字段（阅读篇数、实际时长、查词次数、转化率等）。当前请客户端不要调用，也不要用 `srs/today` 或 `srs/books` 的字段冒充阅读数据。
- `GET /stats/model/effect`：**P2，暂不定义字段**。SRS export 虽有 `model_kind`，但没有 `degraded` 列/导出字段，`fsrs_version` 恒为 null，个性化模型目前未启用；无法把降级样本或版本差异分离，更不能比较出不存在的效果提升。前置条件：SRS 补稳定样本标识/降级标识，train 的真实 active 模型版本可用，有足够用户样本后才立项。本稿不建 `model_effect_comparison` 表。
- 未实现的保留路径不返回 HTTP 200 的「空统计」；在实现前服务不注册该 route（与 docs/02 §6.8 未实现端点按 404 一致）。

### 2.7 替代方案与取舍

| 方案 | 优点 | 不选的原因 |
|---|---|---|
| 从 SRS 现有 export/states 实时聚合（采用） | 不乱写任何库；不依赖已废弃接口；字段可追溯；少一个跨服务改接口的审批 | 全历史分页有 O(历史记录) 成本；数据量变大要上游聚合接口/批准过的新缓存 |
| 直接把 daily_snapshots 当 P0 缓存 | 表已存在、看似简单 | 没有 timezone/updated_at，三列无数据源；会被不同用户时区的缓存和假 0 卡住；本 P0 不读写它 |
| 新建 SRS 专用聚合接口（future） | 服务端一次 COUNT/GROUP，量大有优势 | 需要 SRS 设计+实现+scope，超出本稿单服务范围；P0 按上表实时聚合可先跑通。作为后续优化 |
| stats 直连 svc_srs 查询 | 快 | 违反 AGENTS 红线：跨服务只走 HTTP，不跨库直连 |
| 用 deprecated `GET /srs/internal/states/{user_id}` 枚举 | 一行可拿所有状态 | 已是 deprecated/unbounded 分页；使用旧接口会阻碍它退役。P0 使用 export 的词集 + `states/batch` |
| 返回 `study_minutes:0` 等占位值 | JSON 看起来完整 | 把「没有测量」伪装成真实 0，违反契约的可验证性；直接删掉这些字段 |
| stats 直接用 SRS `/srs/streak` / public read JSON | 少算一遍 | 内部统计只走内部 service token 接口；不能拿用户 token 调公共路由，也要保持 SRS 为 streak 唯一来源语义并在 stats 显式同口径重算 |

### 2.8 明确不做

不存原始复习/词条/文章、不写 `svc_srs`/`svc_read`/`svc_train`/`svc_user`，不新增出题/复习/导入/模型切换，不用 mock 数据，不提供未经定义的 retention/完成率/阅读转化指标，不在 P0 落快照或定时任务，不改 SRS 当前导出字段/scope。

## 3. 影响面

| 维度 | 影响 |
|---|---|
| 表 / 列 | **P0：无 DDL**。不改 `db/baseline/06-svc_stats.sql`，不新增 migration。已存在的 `daily_snapshots` 保持 0 行：本 P0 不读不写、不把它当缓存。`review_forecast` / `model_effect_comparison` 仍不建表（无列、无索引、无约束）。 |
| 账号键 | stats 只用 access token 数字 `sub`（auth 账户 id）作过滤键；不是 `svc_user.users.id`（该表已在 PR #60 删除），没有跨库 FK；下游一样传数字 user_id。修正 [docs/15 §6](../../../15-v2-跨库改造.md) 的过时说明。 |
| 接口 | 新增 [docs/02 §7](../../../../core/02-api-contract.md) 的字段级契约：2 个 P0 GET、1 个 P1 forecast 保留；reading/model effect 明确不冻结字段、不交付。客户端现在只有 `/srs/today`、`/srs/books` 临时汇总；stats 上线前不要切换。既有其他服务契约不变。 |
| stats-service 内部 | 已实现并部署（Python 3.12 + FastAPI + asyncpg）；P0 仅读 SRS；client `stats-service` 的 scope 为 `srs:reviews:export`、`srs:states:read`，不引入新 scope；监听 `127.0.0.1:8004`、网关 `/stats/*`。部署与验收见 [§1.10](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#110-stats-service-p0-实现上线与真实数据验收2026-12-16)。 |
| 上游 SRS / read / train | **不改**现有接口和行为、不加 scope/列。read 需要额外埋点和内部聚合属于后续独立设计，不在本稿。 |
| 已存数据 | 0 行可迁移；不迁移、不回填、无需备份操作。`daily_snapshots` 的旧列不是权威口径。 |
| 文档 | 本设计稿、stats README、docs02 §7、docs03 §6、docs15 §6、docs05 对应状态/待决策项；其他服务文档不改。 |

### 3.1 数据库对齐结论（为何不是「给旧表补列就上」）

当前 baseline `public.daily_snapshots` 的真实定义为：`id bigint identity PK`、`user_id bigint NOT NULL`、`snapshot_date date NOT NULL`、`new_learned/reviewed_count/study_minutes/streak_days/reading_count integer NOT NULL DEFAULT 0`、`correct_rate numeric(5,4) NULL CHECK 0..1`、`avg_new_word_rate numeric(6,4) NULL CHECK 0..1`、`created_at timestamp without time zone NOT NULL DEFAULT now()`；唯一索引 `uk_user_date(user_id,snapshot_date)`。没有 `timezone`、没有 `updated_at`、没有约束能让「没有测量」与「测到 0」区分。

- **结论**：P0 不把这张表当 API 存储。不能 insert 0 充当 study_minutes/reading_count/avg；不能把不同时区压到同一 `(user_id,date)`；也不能把 `created_at` 当重算时间。保持现状空表，等有数据源、有明确缓存需求时另提 data 层 design（含 migration、回填/清理、回滚 SQL）并取得 owner 同意。
- **资料层的事实**：`review_records` 是 SRS 的 append-only 流水（`reviewed_at` UTC timestamp without time zone、`state_before` null 表示首次学习、`rating`、`scheduled_days`、`model_kind`），stats 只经它的 HTTP 契约消费，不入库复制；`user_words.mastery` 经 states/batch 只读。`svc_stats` 保留自己的数据库是部署前提，但 P0 只做 readiness DB ping，不建业务投影表。
- `review_forecast` 已决定**不建表**（P1 实时生成）；`model_effect_comparison` 仍 P2 无表无字段；若将来做快照，另有批准与迁移，不偷偷从空表开始写。
- 数据源没有 `study_minutes`（无计时打点）和阅读行为，`new_word_rate` 的平均也不是「真实阅读时长」。所以 README 的「今日概览」删去 not measurable 的摘要，不端出伪聚合。

## 4. 回滚方式

- 设计文档 PR（#63）：仅文档，`git revert` 该文档提交即可，无数据/DDL 影响。
- P0 实现（2026-12-16 已上线）：服务无持久状态、无 migration、不新增表；回滚是停 stats 单元/回退到前一版代码并移除网关的 `/stats/*` 路由。`daily_snapshots` 在 P0 从未被统计服务读写，不存在数据修复或清库 SQL。
- 若未来单独批准快照 migration，必须在那个 PR 给出可执行回滚 SQL 并在临时库回放；本稿不预授权，也不写入 `db/baseline`。

## 5. 验收标准

### 5.1 设计文档（PR #63，历史检查记录）

| 检查项 | 标准 | 怎么验 |
|---|---|---|
| 文档-only | 无 .py/.ts/SQL/migration/baseline/seed 改动 | `git diff --name-only origin/main...HEAD` 只有 md |
| 契约对齐 | docs02 §7 的 P0 路径、字段、类型、null 和错误可一一对应本稿；所有示例 JSON 可解析 | 人工核对 + JSON 解析 |
| 库对齐 | docs03 §6 / docs15 §6 说明与 baseline06 字段一致；没有声称已改 DDL | 对读 baseline 06 与设计 §3.1 |
| 链接 | 相对链接可达；不新增口令、主机、公网 IP | repo 链接检查（0 broken）+ diff 自查 |

### 5.2 已实现 P0（2026-12-16 验证）

状态：已实现并部署；自动化测试 109 passed，真实链路证据见 [docs/05 §1.10](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#110-stats-service-p0-实现上线与真实数据验收2026-12-16)。下表是本稿的验收边界，实现按此验证。

| 检查项 | 标准 | 怎么验 |
|---|---|---|
| 契约 | `/stats/today`、`/stats/learning/curve` 成功响应逐字段符合 docs02；无 token 401/20001、过期 20002、未知 query/非法 days 400/10001；不暴露 `user_id` 入参 | 契约测试 + 手工 curl 网关 |
| 指标单位 | 首次评分算 `new_learned`+1 且不进 `reviewed_count`/`correct_rate` 分母；同日再次复习才加 `reviewed_count`；`again` 只进分母；无复习 `correct_rate:null`；四舍五入口径一致 | 固定 review 夹具单测；同一脚本对真 PG/SRS export 逐项对照 |
| 时区与 DST | `Asia/Shanghai` 零点边界的记录只入一边；`America/New_York` 的 23/25 小时日按 IANA 时区转换；缺失/非法 `X-User-TZ` 回落并返回解析后的 timezone；不固定 +8 | 时区夹具（含 DST 日）+ 真实 API 回放 |
| 窗口 | `days` 默认 30 / 1–365，`points` 连续恰好 days 天升序，空日 0/0/0/null；`from/to` 含首尾正确；mastery_distribution 对全历史且 unknown/total 正确 | 单元测试 + 边界请求 |
| 不伪造 | 不返回 study_minutes/reading_count/avg_new_word_rate；没有数据源不出现在响应；reading/model/effect 路由不注册 | schema 快照 + 枚举响应键 |
| 非降级 | SRS 超时/500/坏 payload 全返回 502/90003，响应不含 0 值假数据；空用户正常 200 的 0/null，可区分；不返回旧缓存 | 停 srs 或在测试桩注入坏响应 + 真实消费测试 |
| 库 | 整个 P0 验收前后 `svc_stats.daily_snapshots` 行数仍为 0（无 INSERT/UPDATE/DELETE）；没有建 review_forecast/model_effect 表；/readyz 真检 `SELECT 1` | SQL count 前后 + 角色权限/代码审阅 |
| 现实数据 | 真用户从网关注册→抽词→首次学习→次日（必要时测试用户的数据改时间）复习；stats 数值与 SRS export 导出汇总及 `/srs/streak` 一致，mastery 与 states 一致；测试用户最终清理 | 自动化验收脚本 + 台账 §1.10 |
| 上游/部署 | 只经 SRS HTTP 契约；使用 stats client service token scopes；网关暴露 `/stats/*` 且内网路径 403；日志无 token/口令 | 集成测试 + 配置检查 |

### 5.3 owner 确认（随 PR #63 合并）

以下 Q1–Q5 已随设计 PR #63 合并确认为实现约束，不再标为未决；实现未扩大范围。

1. **Q1**：接受 §2.2 的指标定义，特别是 `reviewed_count` 不含首次自评、`correct_rate` 只对非首次复习且 `hard/good/easy` 计对；不再用「记忆保持率」代称它。
2. **Q2**：接受 P0 的只读实时聚合方案：`daily_snapshots` 不读不写、0 行保留；不改 DDL；P1 forecast 实时不建表。将来快照另提数据层 design。
3. **Q3**：接受缺失/非法 `X-User-TZ` 同 SRS 回落 `Asia/Shanghai`，响应回显 `timezone`；所有日界按 IANA 时区，不写用户时区到 user_settings。
4. **Q4**：接受 `/reading` 和 `/model/effect` 先作为阻塞项不交付/无字段契约，等上游数据源与标识补齐后再设计；不得用 mock、0 或跨服务公共用户接口补数。
5. **Q5**：接受 stats 复用已有 SRS scopes `srs:reviews:export`、`srs:states:read` 并新增 auth client `stats-service`（凭据只放环境变量）；不新建 SRS 聚合接口，量级问题作后续优化。

以上确认不包含任何 DDL 执行授权；实现 PR 不写 `daily_snapshots` 也不改 schema。
