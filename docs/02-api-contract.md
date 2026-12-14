# 02 · 跨服务接口契约

> 本文档是字段与格式的唯一权威。与 PRD 冲突时，以 PRD 业务语义为准、本文档字段格式为准。

## 0. 全局约定

| 项 | 值 |
|---|---|
| 传输协议 | HTTP/1.1 或 HTTP/2，POST/GET/PUT/DELETE |
| 数据格式 | JSON（`Content-Type: application/json`） |
| 字符编码 | UTF-8 |
| 时间格式 | ISO 8601，UTC，毫秒精度，例 `2026-12-11T03:20:15.123Z` |
| 数值 | JSON number，禁止用字符串传数字 |
| 布尔 | JSON boolean |
| 枚举值 | 固定字符串，大小写敏感 |

### 0.1 鉴权
- 用户接口：请求头 `Authorization: Bearer <token>`
- 服务间内部接口：请求头 `X-Service: <caller-service-name>`，网关按白名单校验
- `user-service` 是唯一颁发 token 的地方；其他服务验签或调 `user-service` 公开接口校验

### 0.2 统一响应
```json
{ "code": 0, "message": "ok", "data": {} }
```
| HTTP | code | 含义 |
|---|---|---|
| 200 | 0 | 成功 |
| 400 | 1xxxx | 参数错误 |
| 401 | 2xxxx | 未鉴权 / token 无效 |
| 403 | 3xxxx | 无权限 |
| 404 | 4xxxx | 资源不存在 |
| 409 | 5xxxx | 冲突（乐观锁失败 / 重复提交） |
| 500 | 9xxxx | 服务内部错误 |

### 0.3 分页与幂等
- 列表接口统一 `page`（从 1）+ `page_size`，响应含 `total`
- 写操作（评分、保存画布、切换模型）用 `updated_at` 乐观锁，冲突返回 409

## 1. 公共结构体

### WordRef（词简版引用）
```json
{ "word_id": "w_00000042", "lemma": "run", "phonetic_uk": "/rʌn/", "phonetic_us": "/rʌn/", "pos": "v.", "gloss_zh": "跑；运行" }
```

### LearningState（用户对某词的学习状态）
```json
{
  "word_id": "w_00000042",
  "mastery": "learning",          // new | learning | familiar | mastered
  "consecutive_correct_no_hint": 1,
  "total_hints": 0,
  "next_review_at": "2026-12-12T00:00:00.000Z",
  "last_result": "good",           // again | hard | good | easy | null
  "last_reviewed_at": "2026-12-10T03:20:15.000Z"
}
```

### FSRSInterval（train-service.compute 返回）
```json
{ "next_interval_days": 3, "new_stability": 12.5, "retrievability": 0.86 }
```

## 2. user-service（前缀 `/users`）

| 方法 | 路径 | 说明 | 鉴权 |
|---|---|---|---|
| POST | `/auth/register` | 注册 | 无 |
| POST | `/auth/login` | 登录，返回 token | 无 |
| GET | `/me` | 当前用户信息 | 用户 |
| GET | `/me/settings` | 获取设置 | 用户 |
| PUT | `/me/settings` | 更新设置（每日新词量、辨析自动弹出、提示开关） | 用户 |
| GET | `/me/fsrs-model-status` | FSRS 模型状态 + 训练进度 | 用户 |
| POST | `/internal/auth/verify` | 内部：验 token 返 user_id | 服务间 |
| GET | `/internal/settings/{user_id}` | 内部：取用户设置 | 服务间 |

## 3. word-service（前缀 `/words`）

| 方法 | 路径 | 说明 | 鉴权 |
|---|---|---|---|
| GET | `/{word_id}` | 单词详情（释义、词形、例句、关系） | 用户 |
| GET | `/search` | 按拼写/前缀/模糊搜索，`?q=&page=&page_size=` | 用户 |
| GET | `/internal/by-lemma/{lemma}` | 内部：词元归一，返词条 ID | 服务间 |
| GET | `/internal/relations/{word_id}` | 内部：取某词所有关系 | 服务间 |
| GET | `/internal/examples/{word_id}` | 内部：取例句 | 服务间 |
| POST | `/internal/batch` | 内部：按一组 ID 批量取简版 | 服务间 |
| GET | `/internal/normalize` | 内部：词形→词元（`?form=running`） | 服务间 |

## 4. srs-service（前缀 `/srs`）

### 词书
| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/books` | 词书列表 |
| GET | `/books/{book_id}` | 词书详情 + 三层剩余分布 |
| POST | `/books/{book_id}/join` | 加入 / 设为当前词书 |

### 抽词与会话
| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/today` | 今日任务：昨日未通过 → 今日到期 → 今日新词 |
| POST | `/draw` | 生成本日新词包（分层随机） |
| POST | `/skip/{word_id}` | 标记跳过 |
| GET | `/session/new` | 取新词卡片流（支持断点续学 `?session_id=`） |
| POST | `/session/new/submit` | 提交新词自评（不认识/模糊/认识） |
| GET | `/session/review` | 取复习卡片流（`?session_id=` 断点续学） |
| POST | `/session/review/submit` | 提交复习评分（again/hard/good/easy + hint_level） |

### 状态与生词本
| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/state/{word_id}` | 取某词学习状态 |
| GET | `/notebook` | 生词本列表（`?source=reading|srs&page=`） |
| POST | `/notebook/add` | 加入生词本（阅读服务调此接口，不直接写库） |
| DELETE | `/notebook/{word_id}` | 从生词本移除 |
| GET | `/streak` | 连续天数 + 今日结算 |

### 内部接口
| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/internal/states/{user_id}` | 内部：批量取用户对一批词的学习状态（阅读判定生词） |
| GET | `/internal/reviews/export` | 内部：导出全量复习记录（训练中心训练用） |

> `POST /session/review/submit` 响应的 `reviews[]` 额外带 `rating_input`（原始评分；发生提示降档时与 `rating` 不同），
> 便于训练侧区分「用户真实选择」与「实际生效档位」。

#### 4.1 `GET /srs/internal/reviews/export` 参数与字段

训练数据入口，见 [07-fsrs-architecture.md](07-fsrs-architecture.md) §5。

| 参数 | 说明 |
|---|---|
| `user_id` | 必填。一次导出一个用户 |
| `since` / `until` | ISO 8601 UTC，闭区间；缺省 `since` 取该用户首条记录 |
| `page` / `page_size` | 默认 `1` / `1000`，沿用全局分页约定 |

**导出字段白名单**（不含任何用户画像字段）：

```json
{
  "word_id": "w_00000042",
  "rating": "good",
  "hint_level": "none",
  "reviewed_at": "2026-12-15T12:00:00.000Z",
  "interval_before": 6,
  "interval_after": 16,
  "stability_before": 6.2,
  "stability_after": 16.19
}
```

## 5. train-service（前缀 `/train`）

| 方法 | 路径 | 说明 | 鉴权 | 阶段 |
|---|---|---|---|---|
| GET | `/fsrs/params` | 取当前通用冷参数 | 服务间 | P0 |
| POST | `/fsrs/compute` | 算下次间隔（入参：稳定度、间隔、评分、hint） | 服务间 | P0 |
| POST | `/fsrs/curve` | 12 档到期曲线（入参同 `compute`，响应 `by_rating`） | 服务间 | P1 |
| GET | `/fsrs/params/{user_id}` | 取用户个性化参数（无则通用 `v1`） | 服务间 | P2 |
| PUT | `/fsrs/params/{user_id}` | 保存用户个性化参数（`weights` 必须 21 个，版本 +1） | 服务间 | P2 |
| DELETE | `/fsrs/params/{user_id}` | 删除个性化参数，回退通用 | 服务间 | P2 |
| GET | `/fsrs/readiness/{user_id}` | 数据准备度 0–100% + 预计天数 | 服务间 | P1 |
| POST | `/fsrs/train` | 触发训练，立即返回 `202 + task_id`（异步） | 服务间 | P2 |
| GET | `/fsrs/train/status/{user_id}` | 训练进度 / 结果 | 服务间 | P2 |
| POST | `/fsrs/model/switch` | 启用 / 回退模型 | 服务间 | P2 |
| POST | `/internal/models/import` | 内部：接收离线 trainer 产出的 `model.json`（只存候选，不启用） | trainer | P2 |

`srs-service` 每次评分后必须调 `compute`；冷启动期 `compute` 用 `svc_train.fsrs_params_universal`
里的通用参数（**参数是数据，不是代码常量**）。

### 5.1 `POST /train/fsrs/compute` 字段定义

算法与黄金用例见 [06-fsrs.md](06-fsrs.md)。请求：

```json
{
  "user_id": "u_000001",
  "word_id": "w_00000042",
  "rating": "good",
  "hint_level": "none",
  "stability": 2.3065,
  "difficulty": 2.1178,
  "elapsed_days": 1,
  "reviewed_at": "2026-12-11T03:20:15.123Z"
}
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `rating` | string | `again / hard / good / easy` |
| `hint_level` | string | `none / l1 / l2 / l3`，仅留痕；覆盖规则由调用方映射好再传 `rating` |
| `stability` | number \| null | `null` = 首次学习，按初始公式算 |
| `difficulty` | number \| null | 同上 |
| `elapsed_days` | number | 距上次复习天数，`< 0` 按 `0` 处理 |

响应 `data`（即 §1 的 `FSRSInterval`）：

```json
{ "next_interval_days": 7, "new_stability": 7.3155, "new_difficulty": 2.1109, "retrievability": 0.9468 }
```

`retrievability` 在**首次学习**（`stability` 传 `null`）时为 `null`：此时还没有"上次复习"，
保留率无意义，不伪造成 `1.0`。

### 5.2 `POST /train/internal/models/import` 字段定义

离线 trainer（GPU 机）唯一能碰 `svc_train` 的入口，见 [07-fsrs-architecture.md](07-fsrs-architecture.md) §4、§6。

请求：

```json
{
  "user_id": "u_000001",
  "algorithm": "FSRS-6",
  "weights": null,
  "holdout_rmse": 0.2312,
  "baseline_rmse": 0.2487,
  "review_count": 431,
  "word_count": 96,
  "span_days": 15,
  "data_until": "2026-12-15T20:00:00.000Z",
  "git_sha": "9a0f81f",
  "trained_at": "2026-12-16T02:14:00.000Z"
}
```

> `weights` 实际是 21 个浮点数，此处用 `null` 占位以免文档里写出不合法的 JSON。

约束：

- `weights` 必须恰好 **21** 个，且逐项落在 py-fsrs 的 `LOWER/UPPER_BOUNDS` 内，否则 `400 / 10001`
- 落库**在一个事务里**同时写 `user_fsrs_models`（`is_active = false`）和 `training_tasks`
- **不启用**。启用只能走 `POST /fsrs/model/switch`
- `holdout_rmse > baseline_rmse` 时仍允许入库，但 `model/switch` 应拒绝启用

### 5.3 参数候选与模型切换（增补，评审 #3/#4）

> 本节为**增补**：`PUT/DELETE /train/params/{user_id}` 与 `POST /train/fsrs/model/switch` 的实现口径。

**参数状态机**：写入 = 入库候选（`user_fsrs_models.is_active = false`）+ 同事务入队 `training_tasks(status='pending')`；
**入库不等于启用**，启用必须显式 `model/switch`。

`PUT /train/params/{user_id}` 请求（`weights` 必填 21 个；其余可选，仅用于入队训练任务）：

```json
{ "weights": [0.212, 1.2931, 2.3065], "version": "v1", "review_count": 431, "word_count": 96, "span_days": 15 }
```

> `weights` 实际 21 个浮点数，此处截断展示。

响应：`{"user_id": "u_000001", "model_kind": "universal", "is_active": false, "version": "v1"}`——写入后仍是通用模型。

`POST /train/fsrs/model/switch` 请求：

```json
{ "user_id": "u_000001", "kind": "personalized" }
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `kind` | string | `personalized` 启用已入库的候选；`universal` 回退通用参数 |

响应：`{"user_id": "u_000001", "model_kind": "personalized", "is_active": true}`。

- 切 `personalized` 但该用户没有候选模型行 → `404 / 40001`
- 写入总开关 `TRAIN_PARAM_WRITE_ENABLED=false`（生产锁）时，PUT / DELETE / switch / import 一律 `403 / 40005`

## 6. read-service（前缀 `/read`）

| 方法 | 路径 | 说明 | 阶段 |
|---|---|---|---|
| GET | `/articles` | 文章列表（按对你最合适排序） | P0 |
| GET | `/articles/{article_id}` | 文章详情 | P0 |
| GET | `/articles/{article_id}/report` | 阅读前报告（生词率、生词预览） | P0 |
| GET | `/articles/{article_id}/canvas` | 取画布状态 | P0 |
| PUT | `/articles/{article_id}/canvas` | 保存标注（整包覆盖，`updated_at` 乐观锁） | P0 |
| POST | `/articles/{article_id}/lookup` | 划词查询（返简版释义） | P0 |
| GET | `/articles/{article_id}/new-word-rate` | 实时算生词率 | P0 |
| POST | `/articles/import` | 粘贴文本导入 | P1 |
| POST | `/articles/{article_id}/sentences/{idx}/parse` | LLM 语法拆分 | P2 |

## 7. stats-service（前缀 `/stats`）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/today` | 今日概览 |
| GET | `/learning/curve` | 长期学习曲线 + 掌握度分布 |
| GET | `/review/forecast` | 未来 7 天到期量 |
| GET | `/reading` | 阅读数据 |
| GET | `/model/effect` | 模型效果对比（P2） |

`stats-service` 只通过内部接口拉数据聚合，不写业务库。

## 8. 核心调用链路

### 8.1 每日学习主线
```
前端 → srs/today
  srs → user-service 取设置（每日新词量）
  srs → word-service 取卡片内容
  srs → train-service compute  （评分后算下次间隔）
  srs 不可用 compute 时：降级，不推进间隔（见 07 §7）
训练时（离线，GPU 机）：trainer → srs 导出复习记录 → trainer 产出 model.json → train-service 导入
```

### 8.2 阅读主线
```
前端 → read/articles/{id}/report
  read → word-service 词元归一
  read → srs 批量查学习状态判定生词
划词：read → word-service 取词详情
加生词本：read → srs/notebook/add  （走公开接口，不直写库）
```

## 9. P0 最低落地接口清单（开工前必须跑通）

- user: register, login, `/me`, settings 读写, internal verify
- word: `/{id}`, internal by-lemma, internal normalize, internal relations, internal batch
- srs: today, draw, session new/review + submit, state, notebook add/list, internal states, internal reviews export（导出可先空实现）
- train: fsrs params（从 `fsrs_params_universal` 读，已由 seeds 灌入）, fsrs compute（按 [06](06-fsrs.md) 实现真实公式）
- read: articles, report, canvas get/put, lookup, new-word-rate
- stats: today

## 10. 枚举速查

| 枚举 | 值 |
|---|---|
| mastery | new, learning, familiar, mastered |
| rating | again, hard, good, easy |
| self_eval（新词首评） | unknown, vague, known → 映射 again/hard/good |
| hint_level | none, l1, l2, l3 |
| relation_type | synonym, antonym, lookalike, derivative |
| readability | easy, moderate, challenging, hard |
| model_kind | universal, personalized |
