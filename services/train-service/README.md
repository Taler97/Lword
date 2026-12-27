# train-service

FSRS-6 计算与个性化参数。**全系统只有这里实现 FSRS 公式**，其他服务只调用不重算。

## 技术栈

**Python**（已定，2026-12-11）。

- 与离线 `trainer` 同语言——二者共享同一份 FSRS 公式实现，换语言等于公式写两遍（见 [07](../../docs/core/07-fsrs-architecture.md) §1）
- `compute` 是纯算术，**不依赖 PyTorch**；torch 只出现在离线 trainer 侧
- 部署在 B 机，与 srs 同机回环
- **鉴权**：除 `/`、`/healthz`、`/docs` 等公开入口外，所有 `/train/*` 路由要求 auth-service 签发的 EdDSA service token（远端 JWKS；校验 iss/aud/exp/iat/sub/jti/token_use，sub 以 svc: 开头，过期 401/20002）。compute/compute-batch/curve/GET params 要 train:compute；import/switch/PUT·DELETE params 要 train:model:import；角色或 scope 不符 403/30001。鉴权实现见 app/auth.py，TRAIN_AUTH_DISABLED 仅测试用。

## 职责
- `POST /train/fsrs/compute`：给定当前 `(S, D)`、距上次复习天数、评分（again/hard/good/easy），返回 `(S', D', 下次间隔)`
- `POST /train/fsrs/compute-batch`：统一学习流程 v3 的批量入口（1–50 项，同一 `user_id` 一次加载参数快照、逐项同一 FSRS 函数、结果同序；无效整批 400/10001，参数快照不可用 500/90001）
- `POST /train/fsrs/curve`：一次返回四档评分各自的去向后（前端预演）
- `GET /train/fsrs/params`：当前通用冷参数（21 个权重）
- `PUT/DELETE /train/params/{user_id}`：个性化参数覆盖（P2 由 model/switch 触发）
- `POST /train/internal/models/import`：离线 trainer 导入候选模型（**只入库不启用**）

## 不做
- 不直接读写 `learning_states` / `review_records`（唯一写者是 srs-service）
- 不做 HTTP 之外的调度、不扫队列
- 不决定"哪些用户该训练"（那是 model-service P2 的事）

## 目录索引（谁管什么）

| 路径 | 职责 | 备注 |
|---|---|---|
| `app/main.py` | API 层 | 路由、请求校验、统一信封；`_grade_of` 把 `again/hard/good/easy` 或 1..4 归一；`_user_id` 接受 `u_000007`/`7` |
| `app/auth.py` | service token 鉴权 | EdDSA/JWKS、iss/aud/exp/iat/jti/token_use、svc: sub、路由 scope、20001/20002/30001/90002 错误 |
| `app/fsrs.py` | **公式内核（纯函数，21 权重）** | `retrievability`、`initial_stability`、`initial_difficulty_raw`、`initial_difficulty`、`next_difficulty`、`next_stability`、`next_interval`、`compute`、`compute_curve`；`Params` / `ComputeResult` / `Interval` / `FSRSInputError` |
| `app/store.py` | 参数存储抽象 | `ParamStore` 协议、`MemoryParamStore`（默认，进程内）、`DbParamStore`（`svc_train`）；`get_store()` 按 `TRAIN_DATABASE_URL` 选择；`UserParam` 是行记录 |
| `app/db.py` | 数据库访问 | `init_pool` / `close_pool` / `is_ready` / `fetch_one` / `fetch_all` / `fetch_val` / `execute`，只有 store 用 |
| `tests/test_fsrs_golden.py` | 黄金数值 25 例 | 逐条对 docs/core/06 §12 的 S0/D0/R/成功/遗忘/夹取 |
| `tests/test_api.py` | 接口契约 43 例（含 compute-batch） | compute/curve/params 生命周期 + 错误信封 |
| `tests/test_auth.py` | 鉴权 13 例 | JWKS 缓存、scope/路由矩阵、过期/非法 token、service 角色 |
| `tests/test_store_db.py` | 真库 7 例 | 读通用参数 / 个性化写读停用 / 非法权重拒绝（无库则 skip） |
| `tests/test_store_snapshot.py` | 参数快照 strict 5 例 | 通用/个性化快照读取、缺行/损坏 fail-closed、元数据一次读取 |

## 数据流

```mermaid
flowchart TB
    SRS[srs-service<br/>唯一 compute 调用方]
    FE[前端预演（设计；当前生产不直调）]
    CLI[离线 trainer（P2）]
    subgraph train-service
        API[app/main.py<br/>路由·校验·信封]
        FS[app/fsrs.py<br/>纯函数 21 权重]
        ST[app/store.py<br/>get_store()]
    end
    DB[(PostgreSQL<br/>svc_train)]
    SRS -->|POST /train/fsrs/compute-batch| API
    FE -->|POST /train/fsrs/curve| API
    CLI -->|POST /train/internal/models/import| API
    API --> ST
    ST -->|个性化 / 通用参数| DB
    API --> FS
    FS -->|S', D', interval, retrievability| API
```

## 调用链（单条 compute 兼容入口）

```mermaid
sequenceDiagram
    autonumber
    participant SRS as srs-service
    participant API as main.compute
    participant ST as store.get_store()
    participant FS as fsrs.compute
    participant DB as svc_train

    SRS->>API: user_id + rating + hint_level + S + D + elapsed_days
    API->>API: _grade_of(rating) → 1..4；stability 非空必须给 elapsed_days
    API->>ST: get(user_id)
    alt 该用户有个性化参数（is_active）
        ST->>DB: SELECT … FROM user_fsrs_models
    else 无个性化
        ST->>DB: SELECT … FROM fsrs_params_universal ORDER BY enabled_at DESC LIMIT 1
        Note over ST: 库不可用 → 进程内默认权重
    end
    ST-->>API: Params(weights, retention, version)
    API->>FS: compute(stability, difficulty, elapsed_days, grade, params)
    FS-->>API: ComputeResult(S', D', interval, R)
    API-->>SRS: code 0 + next_interval_days / new_stability / new_difficulty / retrievability / model_kind / params_version
```

## 批量 compute（统一学习流程 v3）

- `POST /train/fsrs/compute-batch`，scope `train:compute`。请求 `{user_id, items:[...]}`，items 1–50 项；每项 `item_id`（必填非空 ≤200，同批唯一）、`word_id`（可空）、`rating`、`hint_level`、可空 `stability` / `difficulty`、`elapsed_days`、`reviewed_at`。`stability` 非空必须给 `elapsed_days`；重复 item_id、字段类型/枚举/范围非法整批 `400/10001`。
- 响应 `data={model_kind,params_version,results:[...]}`；每条 result 为 `{item_id,next_interval_days,new_stability,new_difficulty,retrievability}`，results 与 items 同长、同序、item_id 一一对应；新词 stability=null 时 retrievability=null。
- 同 `user_id` 的通用/个性化参数、`model_kind`、`params_version` 由 `store.snapshot()` **一次原子读取**并发使用，不在逐项计算中重读。旧 `MemoryParamStore` 仍可用于本地/测试（默认内存参数）。
- **批量路径 fail-closed**：通用参数缺失、权重 JSON 缺失/损坏、字符转换失败等参数快照错误 → `500/90001`，不回退硬编码默认权重、不返回半批结果。旧单条 `/train/fsrs/compute` 保留兼容；v3 srs 不再逐词调用它。

## 实现策略
## 实现策略

- **纯函数内核**（docs/core/07 §1）：`compute` 不碰 store、不碰 DB，参数显式传入 → 同输入必同输出，黄金用例可逐条复算。
- **参数来源可插拔**：进程内（默认，重启回默认，够调试/演示）↔ PostgreSQL（`TRAIN_DATABASE_URL`）；对外接口与字段完全不变。
- **版本语义**：通用参数 `v<version>`（`fsrs_params_universal` 中 `enabled_at` 最新的一条）；个性化 `u<user_id>`（`user_fsrs_models`，`is_active=false` 即停用并回落通用）。
- **权重护栏**：PUT/import 必须 21 个权重、逐项有限且满足 py-fsrs 的 `LOWER/UPPER`（见 [02 契约](../../docs/core/02-api-contract.md) §5.2）、`0<retention≤1`、`1≤max_interval≤36500`，否则 400；不接受“半有效”的模型。
- **失败语义**：库连不上不阻断启动；单条 `compute` 的旧兼容路径仍用进程内参数/默认回退；`compute-batch` 的 `store.snapshot()` 在通用参数缺失或个性化/通用权重损坏时 `500/90001` fail-closed（不静默用默认值）。坏输入（如 grade 越界、缺 elapsed_days）→ 400，绝不静默算。
- **契约**：字段名与 docs/core/02 §5 逐字一致；新词首评 `retrievability=null`；`model_kind` 必须是 `universal|personalized`。
- **权重只在一个地方**：21 个常量在 `fsrs.py` 顶部（FSRS-6 官方默认，docs/core/06 §9），任何别的文件不得复制粘贴。

## 接口
以 [docs/core/02-api-contract.md](../../docs/core/02-api-contract.md) §5 为准：

```jsonc
// POST /train/fsrs/compute
{ "user_id": "u_000007", "word_id": "w_00000042", "rating": "good",
  "hint_level": "none", "stability": 5.0, "difficulty": 5.0, "elapsed_days": 5 }
// →
{ "code": 0, "data": { "next_interval_days": 17, "new_stability": 17.3615,
  "new_difficulty": 4.9902, "retrievability": 0.9,
  "model_kind": "universal", "params_version": "v1" } }
```

- `stability == null` → 新词首评，走 `S0 = w[rating-1]`，`retrievability` 返回 `null`
- 给了 `stability` 却漏 `elapsed_days` → 400（防止静默按 0 天算出偏大的 S'）

## 算法要点（细节见 docs/core/06）
- `R(t,S) = (1 + FACTOR·t/S)^DECAY`，`DECAY = -0.1542`，`FACTOR = 0.9^(1/DECAY) - 1 = 0.9803464944`
- `D0(G) = w4 - e^(w5·(G-1)) + 1`，夹在 `[1, 10]`；**但在"遗忘后的 D' 回拉"这一步用的是未夹取的 D0(4) = -4.7723**（不等 `w4+1 = 5.1618`），这是最容易抄错的一处
- 间隔：`I = round(S')`，clamp 到 `[1, 36500]`；`next_review = today_local + I`（由 srs-service 算）

## 参数存储（两种实现，按 `TRAIN_DATABASE_URL` 切换）

| 模式 | 触发条件 | 行为 |
|---|---|---|
| 进程内 | 未设 `TRAIN_DATABASE_URL`（默认） | 权重在内存，重启回默认；测试与本地调试够用 |
| PostgreSQL | 设了 `TRAIN_DATABASE_URL` | 读 `fsrs_params_universal`（取 `enabled_at DESC` 最新版），个性化读写 `user_fsrs_models` |

**参数状态机（评审 #3，入库 ≠ 启用）**：

- `PUT /train/params/{user_id}` → 写候选权重（`is_active=false`），并在**同一事务**写 `training_tasks(status='pending')`；
- `POST /train/fsrs/model/switch` → `{"kind":"personalized"}` 才把候选置为启用，`{"kind":"universal"}` 回退通用；没有候选时切换 personal 返回 404；
- `DELETE /train/params/{user_id}` → 删掉该用户的模型行（回退通用请用 switch）。

**写入总开关（生产锁）**：`TRAIN_PARAM_WRITE_ENABLED`（默认 `true`）。设为 `false` 后 PUT / switch / DELETE / import 一律返回 403 `40005`——B 机 2026-12-16 上线时已显式设为 `false`。

- 接口：`GET /train/fsrs/params`、`GET /train/fsrs/compute`… 同前，新增 `POST /train/fsrs/model/switch`。
- `compute` 仍是纯函数：参数由 store 取好再传进去（docs/core/07 §1），同输入必同输出。
- 版本号：通用参数为 `v<version>`；个性化用户为 `u<user_id>`（写库后 `params_version` 会变，srs 侧可直接展示）。
- 连不上库不阻断启动：单条 `compute` 保持旧兼容回退并记日志；统一流程的 `compute-batch` 严格从库内参数快照取数，缺失/损坏即 `500/90001`，不硬编码兜底。

```bash
# 有库时
TRAIN_DATABASE_URL=postgresql://svc_train:<pwd>@127.0.0.1:5432/svc_train uvicorn app.main:app --port 8005
# 真库测试（需先执行 db/baseline/04-svc_train.sql + seeds/01_fsrs_params_universal.sql）
TRAIN_TEST_DATABASE_URL=... pytest -q
```

## B 机部署（2026-12-16 已执行）

- `/opt/train-service/app` + 3.11 site-packages；专用账户 `train-service`，systemd `train-service.service`，只监听 `127.0.0.1:8005`（不接网关，前端不直调；srs 用 service token 调 compute）。
- `/etc/train-service/train-service.env`（root:root 0600）含 svc_train DSN、`TRAIN_AUTH_JWKS_URL=http://127.0.0.1:8001/auth/.well-known/jwks.json`、`TRAIN_AUTH_ISSUER=auth-service`、`TRAIN_AUTH_AUDIENCE=retain-the-word`、`TRAIN_PARAM_WRITE_ENABLED=false`。
- 鉴权环境：`TRAIN_AUTH_JWKS_URL`（生产必填；缺失拒绝启动）、`TRAIN_AUTH_ISSUER`（默认 auth-service）、`TRAIN_AUTH_AUDIENCE`（默认 retain-the-word）。`TRAIN_AUTH_DISABLED=1` 只供测试。
- 上线验收：srs 真实调用 compute 成功（新词首评和到期评分均 degraded=false，间隔 0→2）；停 train-service 后 srs 200 返回 degraded=true，S 与 D 不变、区间不前进，重启后恢复。`/healthz` 公开；文档无 `/readyz` 路由。
- 生产写锁已开 false，import/switch/param 写接口返回 403/40005。模板见 [deploy/train-service.env.example](deploy/train-service.env.example) 与 [deploy/train-service.service](deploy/train-service.service)。

## 跑起来

```bash
cd services/train-service
pip install -e ".[dev]"
pytest -q
uvicorn app.main:app --port 8005
```

依赖：`fastapi`、`uvicorn`、`pydantic`、`asyncpg`、`httpx`、`PyJWT[crypto]`（JWT EdDSA 验签）。有库时使用 svc_train；没有库可用进程内参数。

## 测试现状

- `tests/test_fsrs.py`：70 例 FSRS 单元/边界；`tests/test_fsrs_golden.py`：25 例逐条对 docs/core/06 §12 的黄金数值。
- `tests/test_api.py`：43 例，接口契约、参数候选不启用、switch 启停、写入开关 403、compute-batch 校验/顺序/失败与参数快照只读一次。
- `tests/test_auth.py`：13 例，JWKS、scope 路由矩阵、过期/非法 token、service 角色。
- `tests/test_store_snapshot.py`：5 例，`DbParamStore.snapshot()` 的通用/个性化读取、缺行/坏 JSON fail-closed、只读一次。
- `tests/test_store_db.py`：7 例真实 svc_train（无 `TRAIN_TEST_DATABASE_URL` 则 skip）。
- 2026-12-19 本地合计 **156 passed / 7 skipped（163 collected，未设真库环境变量）**；PR #92 已合并，并随统一学习流程 v3 于 2026-12-19 上线（见 [docs/core/05 §1.24](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#124-统一学习流程-v3-上线与验收2026-12-19已部署)）。
