# 08 · srs-service 决策冻结与接口增补（ADR）

> **历史文档（v1 决策增补，原文保留，不作现行实施依据）。** 2026-12-15 srs Go v2 重写及之后实现已取代旧会话/字段口径；旧 `DELETE /srs/notebook/{word_id}` 的 40004 等已作废。现行字段只认 [docs/core/02-api-contract.md](../core/02-api-contract.md)，前端接入见 [09-前端接口索引](../core/09-前端接口冻结清单.md)，当前状态见 [docs/core/05-progress.md](../core/05-progress.md)。保留本文用于追溯当时决策；与现行文档冲突时以现行文档为准。
> 原状态（2026-12-11）：已冻结，实现按此执行。任何一条要改，改这里 + 同步 02，不要在代码里偷偷改。
> 作者：srs 线（记单词）｜日期：2026-12-11

本文件解决 `docs/00-总览.md` 里挂着的 B-1/B-2/B-6/B-9/X2 五个阻塞项，并把 PRD 里"看起来能做多种解释"的地方钉死成一种。

---

## D-1 分层口径：采用 PRD 的 50 / 35 / 15

**决策**：`book_words.freq_band` 的定义为**词频累计排名分位**：

| band | 含义 | 占比 |
|---|---|---|
| 1 | 高频（排名前 50%） | 50% |
| 2 | 中频（50%–85%） | 35% |
| 3 | 低频（85%–100%） | 15% |

**为什么不是库里的三等分**：库里现在是 2000/2000/2000 机械三等分，这只是"还没按词频重排"的中间态，不是设计口径。PRD 冻结的是 5:3:2，且 5:3:2 的语义基础就是词频分位（高频词才是"该先学"的）。

**srs 侧怎么用**：srs **只消费 `freq_band` 字段，不在运行时算分位**。字段口径的修正属于数据线（word 线）的事：重算分位 → `UPDATE book_words SET freq_band=...`，srs 代码零改动。

**兜底**：若某本书 `freq_band` 为 NULL（历史数据），srs 把它当 band 2 参与抽取，并在响应里不体现——不许因为数据脏就少给用户词。

---

## D-2 "次日"的定义：用户本地时区的次日 00:00

**决策**：新词学完 → `next_review_at = 用户本地时区 (今天+1) 的 00:00:00 转 UTC`。

```
local_today = now.astimezone(tz).date()
next_local  = datetime.combine(local_today + 1day, time(0,0), tzinfo=tz)
next_utc    = next_local.astimezone(timezone.utc)
```

**时区从哪来**：`svc_user.user_settings` **当前没有 timezone 列**（见 `db/baseline/01-svc_user.sql`）。三种做法里选成本最低的：

1. ~~给 user_settings 加 `timezone` 列~~ → 要动 B 人的库，且 DDL 已在基线锁死；
2. 前端在请求头带 `X-User-TZ: Asia/Shanghai`，srs 用它，缺省回落服务配置；
3. **（采用）** 服务配置 `SRS_DEFAULT_TZ`（默认 `Asia/Shanghai`），并**优先读请求头 `X-User-TZ`**。

**理由**：不阻塞交付，不碰别人的库；等 user-service 真加了 timezone 列，只需把 `deps.py` 里读请求头换成读设置，一处改动。

**已知偏差**：用户在海外且前端没传 `X-User-TZ` 时，"次日"会按北京时间算，最多差 12 小时。可接受，记为 P2 债务。

---

## D-3 首评（新词自评）也调用 compute，但失败不阻断

**决策**：新词自评时调用 `POST /train/compute`，`stability=null`，只为拿 `S0/D0`。

- **成功**：`learning_states.stability=S0, difficulty=D0`，`next_review_at=次日`（D-2）。
- **失败/超时**：仍然写 `learning_states`，但 `stability=NULL, difficulty=NULL`，`next_review_at=次日`，`last_result` 正常记，`mastery='learning'`。
- **次日复习时** `stability IS NULL` 视为"首次学习"，重新拿 S0/D0（用当天复习的 rating）。**代价**：极端情况下首次暴露被重复计一次；**收益**：用户的学习记录一条都不丢，且不会因为 trainer 挂了就写不进 SRS。宁可重算一次，不可丢一次。

`interval_after` 在首评场景记 `0`（当天不算间隔），`model_kind` 记实际调用结果（成功 `universal`，失败也 `universal`）。

---

## D-4 积压降新词量的公式

**决策**：`backlog = 到期且未完成的复习词数`。

```
if backlog <= 150:   new_words = settings.daily_new_words          # 用户设定，5~50
else:                new_words = max(5, ceil(settings.daily_new_words * 0.5))
```

- 阈值 150 来自 PRD「复习积压 >150 时分批」。
- 下限 5 与新词设置下限一致，避免"积压一多就彻底不给新词"导致老用户天天零新词。
- 只降当天，不做"欠账累积"——第二天重新算，不搞惩罚性滚雪球。

---

## D-5 某层抽空时的顺延规则

**决策**：某层候选耗尽时，**按剩余各层的可抽池大小比例重分配**，不简单地把缺口全塞给下一层。

```
allocation = 按 5:3:2 求最大余数分配
for band in 1,2,3:   alloc[band] = min(desired[band], len(pool[band]))
shortage = n - sum(alloc)
while shortage > 0 and 还有余量:
    extra = 按「各层剩余可抽数」为权重，对 shortage 求最大余数分配
    alloc[band] += min(extra[band], 余量[band])
```

**为什么不是"缺的全给下一层"**：那会让 band1 抽空后全部涌进 band3（生僻词），单日生词率骤升，违背 PRD「生词率可控」。按剩余池比例分，至少保证难度结构不变形。

**确定性**：同一 `(pool, n, seed)` 必须产出同一组词。层内用 `random.Random(seed).sample`，不依赖数据库 `ORDER BY random()`（不可测、不可重放）。

---

## D-6 compute 调用的超时与重试

**决策**：`timeout=300ms`，`retries=1`（共 2 次尝试），仍失败走 D-3 / 07 降级表。

- 300ms 的来由：docs/07 给的建议值。单次复习的用户可感知等待上限约 1s，留 2 次尝试 + 网络抖动余量。
- 重试只对**超时/连接错误**做；`4xx/5xx` 不重试（重试也还是错，白等 300ms）。
- 降级不抛错、不阻断提交，`review_records.model_kind` 记 `universal`，并打一条 WARN 日志带 `user_id/word_id/elapsed_ms`。

---

## D-7 内部接口 `GET /srs/internal/states/{user_id}` 改为 POST batch

**决策**：新增

```
POST /srs/internal/states/batch
Body: { "user_id": 1, "word_ids": [1,2,3] }
Resp: { "code":0, "data": { "states": [ {word_id, mastery, stability, difficulty, next_review_at, last_result, lapses} ] } }
```

**为什么**：`read-service` 渲染一篇文章，一页可能命中 200~2000 个词元。用 path 里的 user_id 拉**全量**状态是 O(全部已学词)，且响应里塞不下。batch 按需取，单次上限 2000 个 word_id，超了直接 10001。

**兼容**：旧的 `GET /srs/internal/states/{user_id}` 保留，但**只返回分页 500 条**并带 `deprecated: true`，计划 2026-Q1 摘掉。调用方读到 `deprecated` 应改用 batch。

---

## D-8 掌握度（mastery）只做展示，不参与调度

**决策**：`mastery` 由 srs 按下面的规则写，**任何调度决策都不读它**（调度只看 `next_review_at` 与 FSRS 状态）。

```
mastered  : consecutive_correct_no_hint >= 3 且 stability >= 30
familiar  : stability >= 7 或 consecutive_correct_no_hint >= 2
learning  : 有复习记录，其余情况
new       : 从未复习过
```

**为什么**：PRD 明确「FSRS 是唯一调度权威，掌握度只做展示」。这条写进这里，是防止以后有人拿 mastery 去做"跳过复习"的优化。

---

## 接口增补清单（相对 02-契约）

| 变更 | 接口 | 说明 |
|---|---|---|
| 新增 | `POST /srs/internal/states/batch` | D-7 |
| 变更 | `GET /srs/internal/states/{user_id}` | 加 `deprecated: true`，分页 500 |
| 新增请求头 | `X-User-TZ` | D-2，可选，IANA 时区名 |
| 新增响应字段 | `GET /srs/today` → `backlog`, `new_words_effective` | D-4，前端要展示"今天为什么只有 10 个新词" |
| 新增响应字段 | `POST /srs/review/submit` → `degraded: bool` | D-6，降级时前端可提示"排期稍后更新" |
| 新增环境变量 | `SRS_FAKE_COMPUTE=true` | 联调开关：不调 train-service，按固定表返回间隔（again 1 / hard 3 / good 7 / easy 15 天）。`degraded=false`、`reason=fake`，S/D 原样回传供前端展示；前端联调不必等 train 服务 |
| 响应字段统一 | `GET /srs/session/new`、`GET /srs/session/review` → `session_id` | 与请求体 `session_id` 同名（内部列仍叫 `session_uid`）。续学传 `?session_id=` 保持不变 |
| 新增响应字段 | `GET /srs/books`、`GET /srs/books/{id}`、`POST /srs/books/{id}/join` → `learned_count`/`total_count`/`progress`/`completed`/`joined`/`is_current` | D-9，进度实时算 |
| 实现约束 | 无接口变化 | 复习提交/新词提交的多写（记录 + 状态 + 当日抽词标记 + 会话游标）在**同一事务**内，靠 `db.transaction()` 的 ContextVar 让 repo 层自动复用连接 |

---

## D-9 词书进度：实时算，不信任 `user_books.progress`

**决策**：`progress = round(已学词数 / 本书总词数 × 100)`，"已学" = 该用户在 `learning_states` 里 `mastery <> 'new'` 的词（跳过的不算）；`progress >= 98` 时回 `completed: true`（PRD 4.2 "本册完成"）。`user_books.progress` 字段**不再作为读源**（只在 join 时写 0）。

**为什么**：进度是多表事实的聚合，写时维护必然漂移（学词、复习、删库重置都会改）；实时用一条 SQL 聚合，永远与调度状态一致，也省掉"学到一半进程崩了进度没涨"的修复任务。

**代价**：`GET /srs/books` 每本书一次 join + 聚合，词书页（几十本）量级无压力；`GET /srs/books/{id}` 多两条小查询。

---

## 仍需他人拍板（不阻塞我开工，但会影响联调）

| 编号 | 事项 | 影响 | 我现在的默认 |
|---|---|---|---|
| B-4 | `word_relations` / `word_examples` 为空 | 生词率的分词粒度、示例句 | 不影响 srs；read 线的事 |
| B-6 | `idx_form` 非唯一（saw/left/wound） | 阅读侧词元归一 | 不影响 srs |
| B-9 | `user_fsrs_models` 缺 `training_task_id`/`algorithm_version` | 个性化模型追溯 | 我出 migration，不擅自执行 |
| — | 认证方式（JWT 还是 session） | srs 的鉴权依赖 | 先按 HS256 JWT 实现，`sub`=user_id |
| — | user_settings 是否加 `timezone` | D-2 精确度 | 不加，用请求头 |

---

## 本机落地实录（2026-12-11，可复现）

真库跑通之后补的几条，全部是**实现层踩出来的**，不是纸上推演。

### D-10 数据库会话时区必须钉死 UTC

`learning_states.next_review_at` 这类列是 `timestamp without time zone`，约定存 UTC（docs/06 §2）。
但 PG 的 `now()` / `current_date` 按**会话时区**求值：

- app 用参数写入的是 naive UTC（14:29）；
- DDL 默认值、触发器 `set_updated_at()`、运维手工 `UPDATE ... = now()` 却按服务器本地时区（Asia/Shanghai）写（22:29）；
- 两者混在一列里，差 8 小时，复习到期判断会"看起来明明到期了却捞不到"。

**做法**：连接池建连时用启动参数 `server_settings={"timezone": "UTC"}` 钉死。
**不要只在 `init` 钩子里 `SET TIME ZONE`**——asyncpg 连接回池会 `RESET ALL` 把它抹掉，下一次借到该连接的人又回到本地时区；只有启动参数能扛过重置。

> 同一坑也解释了为什么本地"到期复习"集成测试一开始是红的：测试里 `UPDATE ... now() - interval '1 hour'` 写进去的是本地时间。

### D-11 分页接口一律带 `total`

docs/02 §0.3 要求列表响应含 `total`。实现时漏了两处，已补：
`GET /srs/internal/reviews/export` 和 `GET /srs/internal/states/{user_id}` 现在都返回 `total`
（SQL 侧多一条 `count(*)`，同一 where 条件）。

### 本机数据库初始化

| 步骤 | 命令/文件 |
|---|---|
| 建角色+库 | `psql -U postgres -f .local/init-local-db.sql`（本机专用，已 gitignore；口令统一 `devpass2026`） |
| 建表 | `psql -d svc_srs -f db/baseline/03-svc_srs.sql`（同理 01/04） |
| 灌种子 | `psql -d svc_srs -f seeds/02_srs_dev_book.sql`（150/105/45 词） |
| 起服务 | `uvicorn app.main:app --port 8003`，`SRS_INSECURE_DEV_AUTH=true` 免 JWT |

注意：`db/baseline/*.sql` 是**一次性快照**（`CREATE FUNCTION` 不带 IF NOT EXISTS），重复执行会报"已存在"；
重灌要 drop 库重建，或先删函数。多语句别塞进同一条 `psql -c`（会被包进事务块，`DROP DATABASE` 直接报错）。

### 集成测试开关

`tests/test_integration_pg.py` 只有在 `SRS_TEST_DATABASE_URL` 指向真库时才跑，否则整组 skip，
所以 CI 无库也全绿。本机验证命令：

```powershell
$env:SRS_TEST_DATABASE_URL = "postgresql://svc_srs:devpass2026@127.0.0.1:5432/svc_srs"
python -m pytest -q          # 177 passed（含 2 条真库用例）
```

### 已修实现 bug 备忘

| 位置 | 症状 | 修法 |
|---|---|---|
| `repo.create_session` | `($5 \|\| ' hours')::interval` 让 asyncpg 把 int 推断成 text，报 `expected str, got int` | `now() + make_interval(hours => $5)` |
| `db._init_connection` | 时区只 SET 一次，连接回池被 RESET ALL 抹掉 | 改用 `server_settings={"timezone": "UTC"}` |
| `repo.activity_dates` | 同款 `($2 \|\| ' days')::interval`，且 `now()` 是 timestamptz 与 naive 列比较差 8 小时 → `/srs/streak` 500 | 直接用 Python 算 UTC 截止时间传 `$2`（naive datetime） |

### D-12 对外 `word_id` 一律 `w_xxxxxxxx`

评审 #1 指出的「bigint 自增 ID 外露」在 srs 响应里确实存在（`docs/02` §0 的 `w_00000042` 只是文档口径，代码没落地）。已统一：

- 输出：`app/schemas.py:word_ref()` 生成 8 位零填充的 `w_` 前缀；`service.py` 里所有外露点（today / draw / session 视图 / 提交 / 状态 / 生词本）都过它。
- 输入：`parse_id()` 同时接受 `w_00000042`、纯数字、数字字符串；service 层入口也做一次归一，直接调 service 的测试同样安全。
- 内部接口（`/internal/states/batch`、`/internal/reviews/export`）**保留 bigint**：消费方是后端服务与离线导出白名单（`docs/02` §4.1），跨服务约定的是数值 id。

### D-13 降级记录的 `model_kind` = 用户当时生效的模型

评审 #2：降级分支曾硬编码 `model_kind="universal"`，个性化上线后训练侧分不清两桶。现在取 `clients.get_user_settings()` 里的 `model_kind`（拿不到就回退服务端默认）。

语义要写清楚，免得训练侧误用：降级行表示「用户当时跑的是这套模型，但这次没算成」，**不是**该模型的训练样本。训练侧做样本时按 `interval_after > interval_before`（或至少排除相等）过滤降级行。

### D-14 参数状态机：入库 ≠ 启用（评审 #3/#4）

**问题**：`PUT /train/params/{user_id}` 直接 `is_active=true`，等于「写库即上线」；`training_tasks` 没有任何写入方，`model/switch` 只在契约表里存在。

**决策**（实现见 `train/app/store.py`、`train/app/main.py`）：

1. `put()` 写候选：`user_fsrs_models.is_active = false`，并在**同一事务**写 `training_tasks(status='pending')`（可选 `review_count/word_count/span_days`）。
2. 新增 `POST /train/fsrs/model/switch`：`kind=personalized` 才置 `is_active=true`（无候选行 → 404/40001）；`kind=universal` 回退。
3. `DELETE /train/params/{user_id}` 改为**删行**（回退通用用 switch）。
4. 生产锁：`TRAIN_PARAM_WRITE_ENABLED`（默认 `true`），设 `false` 时 PUT/DELETE/switch/import 一律 403/40005。
5. `compute` 仍只读已启用参数（`kind_of` 只看 `is_active`），候选权重不参与调度。

**契约**：见 `docs/02` §5.3（增补口径）；`PUT` 响应 `model_kind=universal, is_active=false` 是新语义，前端联调需注意。

### D-15 user-service 落地口径（token / 内部接口 / 设置字段）

**背景**：A 线缺 user-service，srs 之前只能靠 `SRS_INSECURE_DEV_AUTH` 的 `X-User-Id` 直通；`clients.py` 里的设置读取路径是 `/user/internal/settings/{id}`（单数），契约 §2 写的是 `/users/...`，且没有实现方。

**决策**（实现见 `services/user-service/`）：

1. 技术栈：Python 3.12 + FastAPI + asyncpg；口令 `hashlib.scrypt`、token `hmac-sha256`(HS256) **全部 stdlib**，不新增依赖。（**2026-12-15 技术栈改定 Go**，见 [05](../core/05-progress.md) §4.1；本条为过渡实现记录）
2. token 的 `sub` 必须是**数字 `users.id`**：srs 的 `_to_user_id` 是 `int(str(raw))`，传 `u_000001` 会 401；对外 API 仍返回 `u_000001`。
3. `user_uid` 回填：列是 NOT NULL + UNIQUE，而 uid 依赖自增 id → 同一事务「先插哨兵 `t<uuid4>`，再 `UPDATE user_uid='u_%06d'`」（未改 baseline/DDL）。
4. 内部接口以契约为准：`GET /users/internal/settings/{user_id}`、`POST /users/internal/auth/verify`；srs `clients.py` 的旧 `/user/...` 已改。
5. srs 读设置的三个字段固定为 `daily_new_words` / `hint_enabled` / `fsrs_model_kind`，失败回默认（20 / true / universal）。
6. 未做（有明确归属）：refresh token、邮箱验证、找回密码（契约未定义）；`fsrs-model-status` 的训练进度占位 `not_started`（P2 接 `training_tasks`）。

### 接口冻结（v1，2026-12-12；已作废，仅历史）

> **以下为当时做法，不再执行。** docs/09 已于 2026-12-16 重写为[现行前端接入索引](../core/09-前端接口冻结清单.md)；旧 SRS OpenAPI 已归档为 [docs/api/archive/srs-service-v1.openapi.json](../api/archive/srs-service-v1.openapi.json)，`scripts/dump_openapi.py` 不适用于当前 Go 服务。现行契约与机器可读规格状态见 [docs/02](../core/02-api-contract.md) 与 [docs/api/README.md](../api/README.md)。

- 原记录：前端可直接照抄的字段文档是 v1 docs/09（其中 v1 示例已作废）。
- 原记录：机器可读快照为 v1 srs 与 train；当前 srs 没有现行 OpenAPI 快照。
- 原记录：改路径/字段 → 先改 docs/02 + 本文件 → bump 版本 → 同步 docs/09 与快照。
