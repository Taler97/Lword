# srs-service

词书、分层随机抽词、学习/复习会话、FSRS 调度、生词本。用户每天打开 App 看到的主流程。

## 技术栈

**Go**（已定，2026-12-15）：chi + pgx/sqlc；数据库迁移 goose。

- 选型理由：核心状态机 + 事务编排 + 多下游调用，强类型、context 超时/取消、显式事务与并发控制更合适。
- **迁移状态**：仓库现有代码是迁移前的 Python（FastAPI + asyncpg）过渡实现，且基于 v1 的 10 张表；需按 Go 重写并适配 v2 的 4 张表（见 [05-progress](../../docs/05-progress.md)）。
- **鉴权**：按独立鉴权方案，srs-service 不再自行解码 JWT，统一验证 `auth-service` 签发的 access token；内部接口改用带 scope 的 service token（现有 Python 实现中的自写 JWT 为过渡逻辑）。

## 职责
- 词书管理与切换（同一时间一本当前词书）
- 分层随机抽词（高频 5 / 中频 3 / 低频 2，层内随机、跨天去重、层抽空顺延）
- 新词学习会话 + 自评三档（不认识/模糊/认识 → again/hard/good）
- 复习会话 + 四档评分（忘记/困难/良好/简单），调 train 算下次间隔
- 今日任务编排：昨日未通过 → 今日到期 → 今日新词
- 断点续学
- 生词本（自动收集 + 手动）
- 连续天数、今日结算

## 不做
- **绝对不能**实现 FSRS 公式，必须调 `train-service /train/fsrs/compute`；不可用时**降级**（不推进间隔、次日重试）
- 不存词条正文（调 word-service 取）
- 不做文章相关的事

## 目录索引（谁管什么）

| 路径 | 职责 | 备注 |
|---|---|---|
| `app/main.py` | 应用入口 | lifespan 建/关连接池；异常统一成 `{code,message,data}`；`/healthz` 永远 200、`/readyz` 池未就绪 503 |
| `app/api.py` | HTTP 路由 + 入参校验 | 只做：鉴权 → pydantic 校验 → 调 service → 返回，不写业务规则 |
| `app/schemas.py` | 请求模型 | `Literal` 枚举（self_eval / rating / hint_level / source），非法值统一 10001 |
| `app/auth.py` | 身份解析 | `X-User-Id` 优先，否则 `Authorization: Bearer`；开发态不验签（`SRS_INSECURE_DEV_AUTH`） |
| `app/service.py` | 业务编排（核心） | 今日概览、抽词、会话开/交、生词本、打卡、内部批量与导出；事务边界也在这里 |
| `app/repo.py` | SQL 访问层 | 一函数一 SQL、全参数化；写函数接受可选 `conn`（事务覆盖） |
| `app/clients.py` | 下游调用 | train `compute`（超时/重试/降级/`SRS_FAKE_COMPUTE`）、user `settings` |
| `app/domain/draw.py` | 抽词纯函数 | 5:3:2、`sha256(user,date,book)` 确定性种子、候选去重、比例缩放 |
| `app/domain/ordering.py` | 今日编排纯函数 | again → due → new；积压 >150 分批、新词量减半 |
| `app/domain/mapping.py` | 评分映射纯函数 | 自评三态→四档；提示 L2/L3 降档（good→hard、L3 或重复→again）、清连续正确计数 |
| `app/domain/schedule.py` | 时间纯函数 | 下次复习 = 用户本地“次日 00:00” → UTC；`retrievability` 兜底 |
| `app/domain/streak.py` | 连续天数纯函数 | 按用户本地日算，时区切换不崩 |
| `app/tzctx.py` | 请求上下文时区 | `ContextVar`；`tz_offset` 兼容 IANA 名与 `UTC+08:00` |
| `app/db.py` | 连接池与事务 | asyncpg 可选依赖；`server_settings={"timezone":"UTC"}`；`transaction()` 用 ContextVar 覆盖，repo 复用同一连接 |
| `app/config.py` | 配置 | 纯 `os.environ` + frozen dataclass（不依赖 pydantic-settings） |
| `app/errors.py` | 错误码 | `ApiError(code,message,status)` + 常量表 |
| `tests/conftest.py` | 测试夹具 | 先设环境变量再 import app（时区/假鉴权/日志级别） |
| `tests/fakes.py` | 内存假实现 | `FakeRepo`（有状态的 dict 存储）+ `FakeClients`（固定间隔表） |
| `tests/test_api.py` | HTTP 端到端 17 例 | 走 fake repo/clients，不连库 |
| `tests/test_draw.py` / `test_ordering.py` / `test_mapping.py` / `test_schedule.py` / `test_streak.py` | 纯函数单测 | 规则回归的主体 |
| `tests/test_clients.py` | 下游客户端 8 例 | 重试、5xx 不重试、坏 payload、设置回落 |
| `tests/test_fake_compute.py` | 联调开关 3 例 | `SRS_FAKE_COMPUTE` 与“关闭时不破坏降级老路径” |
| `tests/test_integration_pg.py` | 真库集成 5 例 | 随机 `user_id` 隔离，结束只删自己的行 |

## 数据流

```mermaid
flowchart TB
    subgraph 外部
        FE[前端 / 小程序]
        TR[train-service]
        US[user-service]
    end
    subgraph srs-service
        API[app/api.py<br/>路由·鉴权·校验]
        SVC[app/service.py<br/>业务编排·事务边界]
        DOM[app/domain/*<br/>纯函数规则]
        REPO[app/repo.py<br/>参数化 SQL]
        CLI[app/clients.py<br/>compute / settings]
    end
    DB[(PostgreSQL<br/>svc_srs)]
    FE -->|X-User-Id, X-User-TZ| API
    API --> SVC
    SVC --> DOM
    SVC --> REPO
    SVC --> CLI
    CLI -->|POST /train/fsrs/compute| TR
    CLI -->|GET 用户设置| US
    REPO --> DB
```

## 调用链（关键路径）

**复习提交**（最重的一条，串了时区、下游、事务）：

```mermaid
sequenceDiagram
    autonumber
    participant FE as 前端
    participant API as api.submit_review
    participant SVC as service.submit_review
    participant CLI as clients→train
    participant RPO as repo
    participant DB as PostgreSQL

    FE->>API: POST /srs/session/review/submit
    API->>API: pydantic 校验 + 解析 user_id
    API->>SVC: submit_review(user_id, session_id, word_id, rating, hint_level, now)
    SVC->>RPO: 读会话 / 读 learning_states / 查 draw_id
    SVC->>CLI: compute(elapsed_days, rating, hint_level, S, D)
    alt train 正常
        CLI-->>SVC: S', D', next_interval_days
    else 超时 / 5xx / 坏 payload
        CLI-->>SVC: degraded=True + reason
        Note over SVC: 不推进 S/D；间隔不变；next_review=次日；记录照写
    end
    SVC->>RPO: 事务：INSERT review_records + UPSERT learning_states + 推进 cursor
    RPO->>DB: 一个事务落库
    SVC-->>API: 呈现数据
    API-->>FE: code 0 + data
```

**今日概览**：`GET /srs/today` → `service.today` → `repo` 拉 again/due 计数、状态、打卡日、今日抽词 → `domain/ordering.build_today`（本地日）→ 若默认池为空则按 5:3:2 预生成候选 → 返回。

**学新词提交**：`POST /srs/session/new/submit` → 自评三态 → `domain/mapping` 映射四档 → `clients.compute`（同样可降级）→ `repo` 同事务写 `new_word_records` + `learning_states`（`mastery=learning`，`next_review_at=次日 00:00`）。

## 实现策略

- **三层切分**：`api`（HTTP 语义）→ `service`（规则 + 事务）→ `domain`（纯函数，可脱离数据库单测）+ `repo`（SQL）。`domain/` 不 import asyncpg，规则改动只改纯函数。
- **单一写入者**：`learning_states` / `review_records` 只有本服务写；train-service 只算不写（docs/07 §1）。
- **计算不可靠时的语义（D-3）**：降级 = 不推进 S/D、间隔不变、`next_review_at` 顺延次日、`review_records` 照写（`model_kind` 标 universal）——训练数据不断，学习进度不前。
- **事务覆盖而非全局连接**：`db.transaction()` 把连接塞进 ContextVar，repo 内 `transaction() or pool.acquire()` 自动加入；复习/新词/加生词本各自是**一个**事务，不会出现“记录写了状态没更”。
- **幂等**：抽词靠 `(user_id, draw_date)` 唯一键（同日重复 → `reused=true`）；选词书用 upsert；重复移出生词本 → 40003。
- **确定性**：同日抽词种子 = `sha256(user_id:date:book_id[-scope])`，并发同日只收敛到一批（已用 8 并发验证）。
- **时区**：所有“日”按用户本地日（`X-User-TZ` → ContextVar）；库里时间列是 `timestamp without time zone` 的 UTC，连接池用启动参数 `server_settings={"timezone":"UTC"}` 钉死（D-10）。
- **进度口径**：`progress = 已学/总词`，≥98% 记 `completed`（D-6）；列表用一条聚合 SQL 批量取，详情单本聚合，避免 N+1。
- **依赖可缺省**：asyncpg 未装进程仍起（仅 healthz 可用，业务接口明确报错）；train 不可用走 fake/降级；user 不可用回落默认设置（20 词/天）。
- **测试双轨**：规则/HTTP 用 `tests/fakes.py`（快、确定）；SQL 用真 PG（抓类型、时区、事务、并发错误）。

## 接口
以 [docs/02-api-contract.md](../../docs/02-api-contract.md) §4 为准，前缀 `/srs`：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/srs/books?category=` | 词书列表（含 `learned_count`/`progress`/`joined`/`is_current`/`completed`） |
| GET | `/srs/books/{id}` | 词书详情（进度按"已学词/总词"实时算，98% = 本册完成） |
| POST | `/srs/books/{id}/join` | 选词书（幂等，切当前书不丢进度） |
| GET | `/srs/today` | 今日任务：again / due / new 三段 + 积压告警 |
| POST | `/srs/draw` | 抽词（同日幂等；`reused=true` 表示命中今日抽词） |
| POST | `/srs/skip/{word_id}` | 跳过新词（记 `skipped`，当天不再抽到） |
| GET | `/srs/session/new?session_id=` | 开新词会话 / 断点续学 |
| POST | `/srs/session/new/submit` | `{session_id, word_id, self_eval}` |
| GET | `/srs/session/review?session_id=` | 开复习会话 / 断点续学 |
| POST | `/srs/session/review/submit` | `{session_id, word_id, rating, hint_level}` |
| GET | `/srs/state/{word_id}` | 单词学习状态 |
| GET | `/srs/notebook?source=&page=&page_size=` | 生词本（可按来源筛） |
| POST | `/srs/notebook/add` | 手动加入 |
| DELETE | `/srs/notebook/{word_id}` | 移出（重复移除 → 404/40003） |
| GET | `/srs/streak` | 连续天数 |
| POST | `/srs/internal/states/batch` | 批量查状态（给 read 判生词），>2000 → 10003 |
| GET | `/srs/internal/states/{user_id}` | 全量分页（deprecated，训练走下面这个） |
| GET | `/srs/internal/reviews/export` | 复习记录导出（白名单字段，给 train 训练） |

身份：`X-User-Id`（或 `Authorization: Bearer <JWT>`），时区：`X-User-TZ`（IANA 名，缺省 `SRS_DEFAULT_TZ`）。

## 设计决定（与 docs/02、docs/07 对齐）
- **D-1 ID**：库内主键 bigint，接口直接收发整数字符串（`u_0007` 这类前缀由网关/前端呈现，服务不做装饰）。
- **D-2 时区**：`X-User-TZ` 进 ContextVar（`app/tzctx.py`），"次日 00:00" 一律按用户本地日算，转 UTC 落库。
- **D-3 compute 降级**：超时/5xx/坏 payload 一律 `degraded=true`，不推进 S/D、间隔不变、`next_review_at` 顺延次日，`review_records` 照写（训练数据不断）。
- **D-4 每日抽词幂等**：`daily_draws` 唯一键 `(user_id, draw_date)`，重复调用返回 `reused=true`。
- **D-5 抽词去重**：已学过 ∪ 已跳过 ∪ 今日已抽，全部排除；候选不足时按 5:3:2 的比例缩放而不是硬凑。

## 自有库
`svc_srs`：`books`、`book_words`、`user_books`、`daily_draws`、`daily_draw_words`、`learning_states`、`review_records`、`new_word_records`、`sessions`、`notebook_entries`。详见 [docs/03-db-schema.md](../../docs/03-db-schema.md) 第 3 节。

**核心表**：`learning_states`（每用户每词一行，复习队列扫 `idx_user_next_review`）；`review_records`（训练导出源）。

## 跑起来

```bash
cd services/srs-service
python -m venv .venv && . .venv/bin/activate
pip install -e ".[dev]"
pytest -q
uvicorn app.main:app --port 8002
```

**本地联调前先灌一本样例词书**（否则抽词无词可抽）：

```bash
psql "postgresql://svc_srs:<pwd>@<host>:5432/svc_srs" -f ../../seeds/02_srs_dev_book.sql
curl -H "X-User-Id: 7" -X POST localhost:8002/srs/books/1/join
curl -H "X-User-Id: 7" -X POST localhost:8002/srs/draw
```

`/healthz` 只要进程活着就 200（容器探针不会被数据库故障拖进重启循环）；
`/readyz` 在连接池未就绪时返回 503。启动时连不上库默认只告警不退出，
要"连不上就退出"的生产语义，设 `SRS_STRICT_STARTUP=true`。

**没有 train-service 也能跑完整学习流程**：设 `SRS_FAKE_COMPUTE=true`，提交新词/复习时
按固定表返回间隔（again 1 / hard 3 / good 7 / easy 15 天，`degraded=false`、`reason=fake`），
适合前端联调或演示；它不写假稳定性，S/D 原样回传。

## 真库联调（推荐，比 fake 更能抓 SQL 错）

`tests/test_integration_pg.py` 默认 skip，只有给了真库才跑：

```bash
export SRS_TEST_DATABASE_URL="postgresql://svc_srs:<pwd>@127.0.0.1:5432/svc_srs"
pytest -q                 # 含 2 条真库用例：学新词落库 / 到期复习走记录
```

它会用随机 9 位 `user_id` 隔离数据，跑完只删自己的行，不碰种子词库。

**时间列有个关键约定**：库里是 `timestamp without time zone` 存 UTC。
应用的 `now()` 是 naive UTC，而 PG 的 `now()` 按**会话时区**算，
所以连接池必须用启动参数 `server_settings={"timezone": "UTC"}` 钉死（`app/db.py`）。
只在 `init` 钩子里 `SET TIME ZONE` 不够——asyncpg 回池会 `RESET ALL` 抹掉它。
详见 [docs/08](../../docs/08-srs-决策与接口增补.md) D-10。

依赖：`fastapi`、`uvicorn`、`pydantic`、`asyncpg`、`httpx`、`tzdata`。`asyncpg` 缺失时进程仍可启动（仅 `/healthz` 可用），所有取数接口会明确报错，不会静默返回空。

## 测试现状
- `tests/test_fsrs_golden.py`：不测本服务（FSRS 在 train-service）
- `tests/test_api.py`：17 个 HTTP 端到端用例（fake repo/clients），覆盖抽词配额、幂等、次日到期、提示降档、降级不写脏、断点续学、生词本、内部导出
- `tests/test_clients.py`：8 个下游客户端用例（重试、5xx 不重试、坏 payload、设置回落）
- `tests/test_fake_compute.py`：3 例，验证 `SRS_FAKE_COMPUTE` 开关，以及"开关关着时降级老路径不被破坏"
- `tests/test_integration_pg.py`：5 例真实 PG（学新词落库 / 到期复习 / 事务回滚 / 事务提交 / 并发抽词只收敛一批）
- 合计 **185 passed**（含 5 例真库；无库时 180 passed / 5 skipped）

## P0 交付
- [x] 词书管理、分层抽词
- [x] 学习 / 复习会话 + 提交
- [x] 调 train.compute 算间隔（含降级）
- [x] 断点续学、生词本、连续天数
- [x] 内部接口：批量查学习状态、导出复习记录
- [x] 真实 PostgreSQL 集成测试（`tests/test_integration_pg.py`）
- [ ] 与 word-service 联调（词条正文、释义、发音）
- [ ] `draw` 的并发幂等仍靠唯一约束兜底（`ON CONFLICT DO NOTHING`），未压测
- [ ] 复习提交/新词提交已同事务；draw 的并发幂等仍靠唯一约束兜底
