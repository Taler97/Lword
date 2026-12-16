# srs-service API 文档

> 给**调用方**看的：从哪儿取、传什么、拿回什么。字段与当前分支实现同步。
> 实现依据：[srs-service v2 重写设计稿](design/srs-service-v2重写设计稿.md)；跨服务契约权威为 [docs/02-api-contract.md](../../docs/02-api-contract.md) §4，冲突时以契约为准并提 issue。
> 本文对应当前 Go v2 实现（[PR #58](https://github.com/Taler97/retain-the-word/pull/58) 已合并）；2026-12-16 已在 B 机部署（`127.0.0.1:8003`，网关 `/srs/*`），同日生词本按获批设计实现上线（[docs/05 §1.13](../../docs/05-progress.md)）。旧 Python 实现已删除。

- 前缀：`/srs`；默认监听 `:8003`（`SRS_LISTEN_ADDR` 可改；2026-12-16 已把冲突的 :8002 改为 :8003）。健康检查在根路径，不加 `/srs`。
- 内容：词书、今日任务、抽词、新词/复习会话、跳过、单词状态、连续天数、生词本，以及内部状态/训练导出。

## 0. 快速上手

```bash
# 用户 token：查词书、看今日任务
curl -s "http://127.0.0.1:8003/srs/books" \
  -H "Authorization: Bearer <user_access_token>" -H "X-User-TZ: Asia/Shanghai"

# 用户 token：提交复习评分
curl -s -X POST "http://127.0.0.1:8003/srs/session/review/submit" \
  -H "Authorization: Bearer <user_access_token>" -H "Content-Type: application/json" \
  -d "{\"word_id\":\"w_00000042\",\"rating\":\"good\",\"hint_level\":\"none\"}"

# 服务 token：按 ID 批量查学习状态
curl -s -X POST "http://127.0.0.1:8003/srs/internal/states/batch" \
  -H "Authorization: Bearer <service_token>" -H "Content-Type: application/json" \
  -d "{\"user_id\":1,\"word_ids\":[\"w_00000042\"]}"
```

所有接口（含健康检查与错误）都返回统一信封，无裸 JSON / 204：

```json
{ "code": 0, "message": "ok", "data": { } }
```

成功 `code = 0`；失败 HTTP 状态非 2xx、`code` 为业务错误码、`data = null`。**按 HTTP 状态与 `code` 分支，不要解析 `message`**（中文提示可能调整）。

## 1. 公共约定与鉴权

### 1.1 鉴权

| 接口组 | 凭证 | 说明 |
|---|---|---|
| 用户路由（下方标「用户」） | auth-service **用户** access token，`token_use="user"` | 本服务经 auth-service JWKS 本地验签 EdDSA 签名并校验 `iss/aud/exp/iat`、claims；按已验签的数值 `sub` 定位用户，不信任自报用户 ID |
| 内部路由（下方标「服务」） | auth-service **服务** token，`token_use="service"` | 另需对应 scope，见各接口 |
| `/healthz`、`/readyz` | 无 | 不带 token |

- 请求头：`Authorization: Bearer <token>`（Bearer 不区分大小写）。不接受 `X-User-Id`、`X-Internal-Token` 等旁路身份头。
- 缺 token / 非法 / 验签失败 → `401` + `20001`；token 过期 → `401` + `20002`；用错 token 类型或缺 scope → `403` + `30001`。
- 用户路由可带 `X-User-TZ: Asia/Shanghai`（IANA 时区名），影响本地日期、日界和新词/复习的次日时间；缺失或非法时回退服务默认时区（`SRS_DEFAULT_TZ`，默认 `Asia/Shanghai`）。内部路由不使用该头。
- scope：状态批量与旧分页要 `srs:states:read`；训练导出要 `srs:reviews:export`；生词本内部写入要 `srs:notebook:write`（仅授予 read-service）。

### 1.2 格式约定

- 对外 ID 都是字符串：`word_id` 匹配 `^w_[0-9]{8}$`，`book_id` 匹配 `^b_[a-z0-9_]{1,29}$`；非法 → `400` + `10001`。只有内部协议的 `user_id` 是正整数（数值）。
- 响应里的时间为 UTC ISO 8601 毫秒字符串，如 `2026-12-16T07:57:00.000Z`；`date` / `draw_date` 是用户本地日期 `YYYY-MM-DD`。
- 写请求体是单个 JSON 对象，最大 1 MiB；缺失必填体、非法 JSON 或多段 JSON → `400` + `10001`。`POST /srs/draw` 可省略请求体。
- `cursor` 是 `daily_draws` 中「下一个未处理新词」的零基下标，只前进不倒退。提交、跳过、续学都在当前游标上操作；游标/状态快照不匹配返回 `409`，调用方应重新取当前会话，不要盲目重放写请求。
- 新词上限 `new_words_effective` 由设置的 `daily_new_words` 与当前到期 `backlog` 折算：配置 0 → 0；`backlog <= 150` → 配置值；否则 → `max(ceil(配置值 / 2), 5)`（当前 Go 实现口径）。

### 1.3 上游失败

依赖 user-service / word-service 不可用（包括 user-service 的 `current_book_uid` 写入未生效）→ `502` + `90001`，`message` 为 `依赖服务暂不可用`，不泄露内部 URL 或凭据。评分调用 train-service 失败是例外：**不返回 502**，按降级返回 200，见 §4.2、§4.4。

## 2. 接口一览

| 方法 | 路径（前缀 `/srs`） | 用途 | 鉴权 |
|---|---|---|---|
| GET | `/books`、`/books/{book_id}` | 词书列表 / 详情 | 用户 |
| POST | `/books/{book_id}/join` | 设为当前词书 | 用户 |
| GET | `/today` | 今日任务分组 | 用户 |
| POST | `/draw` | 生成 / 重放当日新词包 | 用户 |
| GET | `/session/new` | 取当前抽取快照与剩余新词 | 用户 |
| POST | `/session/new/submit` | 提交当前新词自评 | 用户 |
| GET | `/session/review` | 取当前到期复习词 | 用户 |
| POST | `/session/review/submit` | 提交复习评分 | 用户 |
| POST | `/skip/{word_id}` | 跳过当前新词 | 用户 |
| GET | `/state/{word_id}` | 单词状态 | 用户 |
| GET | `/streak` | 学习连续天数 | 用户 |
| GET / POST / DELETE | `/notebook`、`/notebook/add`、`/notebook/{word_id}` | 生词本列表 / 添加 / 软删（已实现） | 用户 |
| POST | `/internal/states/batch` | 批量查学习状态 | 服务 `srs:states:read` |
| GET | `/internal/states/{user_id}` | 旧状态分页（已弃用） | 服务 `srs:states:read` |
| GET | `/internal/reviews/export` | 训练数据导出 | 服务 `srs:reviews:export` |
| POST | `/internal/notebook/add` | 生词本内部写入（仅 read-service） | 服务 `srs:notebook:write` |
| GET | `/healthz`、`/readyz`（无 `/srs` 前缀） | 存活 / 数据库就绪 | 无 |

## 3. 词书、今日与抽词

### 3.1 `GET /srs/books` —— 词书列表

可选查询参数 `category`（精确匹配，空则不过滤）；无分页，未命中返回 `[]`。

**响应 `data`**（数组元素）：

```json
[
  {
    "id": "b_cet4_core",
    "name": "四级核心",
    "description": "",
    "total_count": 1500,
    "learned_count": 300,
    "progress": 20,
    "joined": true,
    "is_current": true,
    "completed": false,
    "category": "cet4",
    "difficulty": 2
  }
]
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | string | `b_…` |
| `name` | string | 词书名 |
| `description` | string | 当前实现返回空字符串（`books` 表无描述列） |
| `total_count` | integer | `books.word_uids` 的总词数 |
| `learned_count` | integer | 本书内已学词数：`fsrs_state IS NOT NULL AND skipped_at IS NULL`；跳过不算已学 |
| `progress` | integer | `learned_count / total_count` 的百分数，四舍五入到偶数并限 0–100；总数为 0 时为 0 |
| `completed` | boolean | `progress >= 98` |
| `joined`、`is_current` | boolean | 是否为 user-service 设置中的当前词书；当前实现两者恒相同（没有独立的历史「已加入」集合） |
| `category` | string | 词书分类，可能为空字符串 |
| `difficulty` | integer | 词书难度原值 |
| `band_remaining` | object | 仅详情有，见 §3.2；列表响应不含此字段 |

### 3.2 `GET /srs/books/{book_id}` —— 词书详情

返回同 §3.1 的单个对象，并**额外**带频段剩余量：

```json
{
  "id": "b_cet4_core", "name": "四级核心", "description": "",
  "total_count": 1500, "learned_count": 300, "progress": 20,
  "joined": true, "is_current": true, "completed": false,
  "category": "cet4", "difficulty": 2,
  "band_remaining": { "1": 42, "2": 38, "3": 15 }
}
```

`band_remaining` 始终含 `"1"`、`"2"`、`"3"` 三键，表示本书 `word_uids` 中尚未在 `user_words` 有任何记录的词数（已学、已跳过都不计）。频段来自 word-service 的 `freq_band`，只认 1/2/3，其余或缺失回落为 2；word-service 不可用 → 502。因此 `band_remaining` 之和可能小于 `total_count - learned_count`（差值可为被跳过的词）。

错误：ID 非法 → `400` + `10001`；词书不存在 → `404` + `40002`；当前实现仅支持 `kind=static`，动态词书 → `400` + `10001`。

### 3.3 `POST /srs/books/{book_id}/join` —— 设为当前词书

无请求体。幂等把 user-service 的 `current_book_uid` 设为该词书，并用当前用户 token 透传 `PUT /users/me/settings`。写完会**回读校验**；当前书未变成目标值（例如旧 user-service 忽略该字段）→ `502` + `90001`（消息 `依赖服务暂不可用`），不会假装成功。不写 srs 数据库；不新建学习记录。

**响应 `data`**：

```json
{
  "book_id": "b_cet4_core",
  "is_current": true,
  "progress": 20,
  "total_count": 1500,
  "learned_count": 300,
  "completed": false
}
```

错误：ID 非法 / 动态词书 → 400；不存在 → 404 + 40002；user-service 写入或回读失败 → 502。联调前提见 §8。

### 3.4 `GET /srs/today` —— 今日任务

无参数。使用当前词书和用户时区；若今天当前书尚未抽词，会按 §3.5 规则**懒创建**当日 `daily_draws`（幂等）。

**响应 `data`**（数值仅示意）：

```json
{
  "date": "2026-12-16",
  "total": 2,
  "backlog": 1,
  "deferred_due": 0,
  "new_words_effective": 1,
  "sections": {
    "again": [],
    "due": [
      { "word_id": "w_00000041", "kind": "due", "next_review_at": "2026-12-16T03:00:00.000Z", "overdue_days": 0, "band": null, "last_result": "good" }
    ],
    "new": [
      { "word_id": "w_00000042", "kind": "new", "next_review_at": null, "overdue_days": 0, "band": 1, "last_result": null }
    ]
  }
}
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `date` | string | 用户本地日期 `YYYY-MM-DD` |
| `total` | integer | 本次 `sections` 返回条目总数（截断后） |
| `backlog` | integer | 当前用户全部已学、未跳过且 `next_review_at <= now` 的词数（截断前） |
| `deferred_due` | integer | `due` 段因单次上限 150 条而未展示的数量；`again` 和 `new` 不计入该值 |
| `new_words_effective` | integer | 按 §1.2 折算后的今日新词上限；`new` 还受当日已处理 cursor 约束 |
| `sections.again` | object[] | 昨日未通过优先：`last_result="again"` 且上次到期在今日零点前；按 `next_review_at`（null 在前）再按 `word_id` 升序 |
| `sections.due` | object[] | 其余已到期词，按 `next_review_at`、`word_id` 升序；最多 150 条 |
| `sections.new` | object[] | 当前 draw 中 `cursor` 之后尚未处理的新词，按频段升序再按 `word_id` 升序；最多 `new_words_effective` 条 |

`sections.*[]` 的条目字段：

| 字段 | 类型 | 说明 |
|---|---|---|
| `word_id` | string | 词 ID |
| `kind` | string | `again` / `due` / `new` |
| `next_review_at` | string \| null | 上次安排的复习时间；`new` 为 null |
| `overdue_days` | integer | 响应保留字段；当前实现未填充，恒为 0 |
| `band` | integer \| null | 仅 `new` 有（1–3）；`again` / `due` 为 null |
| `last_result` | string \| null | 上次生效评分；`new` 为 null |

错误：尚未选当前书 → `400` + `10001`；设置/词频依赖失败 → 502；没有抽词记录不会报错（懒创建）。

### 3.5 `POST /srs/draw` —— 当日新词包

请求体可省略；可选 `{ "book_id": "b_cet4_core" }`。省略时用当前书；显式指定只影响本次抽词，**不会切换当前书**，而 `/today`、`/session/new` 永远只读当前书。

```json
{ "book_id": "b_cet4_core" }
```

**响应 `data`**（数值仅示意）：

```json
{
  "draw_date": "2026-12-16",
  "book_id": "b_cet4_core",
  "words": [
    { "word_id": "w_00000042", "freq_band": 1 },
    { "word_id": "w_00000077", "freq_band": 2 }
  ],
  "per_band": { "1": 1, "2": 1, "3": 0 },
  "backlog": 0,
  "new_words_effective": 20,
  "shortage": 18,
  "reused": false,
  "cursor": 0,
  "total": 2,
  "done": false
}
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `draw_date` | string | 用户本地日期 `YYYY-MM-DD`；draw 按 `(user_id, draw_date, book_id)` 唯一 |
| `book_id` | string | 本次词包所属词书 |
| `words[]` | object[] | `word_id`（string）与 `freq_band`（integer 1/2/3）；这是**完整**当日词包，不是 cursor 后剩余部分 |
| `per_band` | object | 实际抽中各频段数量；始终含键 `"1"`、`"2"`、`"3"` |
| `backlog` | integer | 本次请求时刻的到期总数（不是 draw 冻结值） |
| `new_words_effective` | integer | 本次请求时刻按 §1.2 算出的当日新词上限（不是 draw 冻结值） |
| `shortage` | integer | 首次生成时 = `max(new_words_effective - len(words), 0)`；**复用已有 draw 时当前实现固定回 0** |
| `reused` | boolean | 是否复用了已存在的 draw（含并发生成冲突后读回） |
| `cursor` | integer | 该 draw 当前已处理进度；后续提交/跳过只增不减 |
| `total` | integer | `words.length`（完整词包大小） |
| `done` | boolean | `cursor >= total`，即新词已全部处理 |

- **候选**：当前书词表减去 `user_words` 已有的任何行（已学、已跳过都排除）。因此重放 draw 不会补回已处理词，也不会重置 cursor。
- **首次生成**：用 word-service 批量取候选的 `freq_band`（缺失/异常落 band 2；word-service 失败直接 502）。按 5:3:2 最大余数分配，再用确定性哈希排序抽样（种子含 user_id、本地日期、book_id）；频段不足时先按可用量，再从有余额的频段按最大余数补足，总额不超过目标上限，仍不够才报 `shortage`。同一输入可重放，跨用户/日期/书隔离。
- **幂等**：同用户同日同书的重复 `POST` 返回**同一批 word_id、同一顺序和同一游标**（`reused:true`），即使有人已学词也不重算；不同书是不同词包。

错误：`book_id` 空串/非法 → 400 + 10001；未选当前书 → 400；词书不存在 → 404 + 40002；动态词书 → 400；设置或词频上游失败 → 502；极少数写入冲突 → 500 + 90001（可重试）。

## 4. 新词与复习会话

> 没有服务端 `session_id` / `expires_at`。新词靠当日 draw 的持久 `cursor` 续学；复习没有游标，每次都是「此刻到期」的新集合。

### 4.1 `GET /srs/session/new` —— 剩余新词与当前游标

可选查询参数 `cursor=<非负整数>`：客户端回传自己看到的游标作乐观校验；不带则直接返回当前状态。带了但不等于服务端当前游标 → `409` + `50001`（消息含当前值），负数/非整数 → 400。可用不带参数的请求重新取得当前游标。此接口必要时会懒创建当日 draw；正常不丢进度。

**响应 `data`**（数值仅示意）：

```json
{
  "kind": "new",
  "total": 2,
  "cursor": 0,
  "done": false,
  "words": [
    { "word_id": "w_00000042", "index": 0, "freq_band": 1 },
    { "word_id": "w_00000077", "index": 1, "freq_band": 2 }
  ]
}
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `kind` | string | 固定 `new` |
| `total` | integer | 当日 draw 完整词包长度 |
| `cursor` | integer | 服务端当前 cursor（下一个未处理项的下标） |
| `done` | boolean | `cursor >= total` |
| `words[]` | object[] | 当前 cursor 及之后的剩余词，按 draw 中的顺序；`index` 是该词在完整词包内的绝对零基下标；`freq_band` 为 1/2/3。没有 `words.length` 分页上限 |

错误：未选当前书 → 400 + 10001；游标不匹配 → 409 + 50001；设置/词频上游失败 → 502。无 session 字段。

### 4.2 `POST /srs/session/new/submit` —— 提交当前新词自评

```json
{ "word_id": "w_00000042", "self_eval": "known" }
```

`self_eval` 是用户对「刚学的新词」的自评，服务端映射为评分再调用 train compute：

| `self_eval` | 生效 `rating` |
|---|---|
| `unknown` | `again` |
| `vague` | `hard` |
| `known` | `good` |

**响应 `data`**：

```json
{
  "word_id": "w_00000042",
  "rating": "good",
  "next_review_at": "2026-12-16T16:00:00.000Z",
  "next_index": 1,
  "cursor": 1,
  "total": 2,
  "done": false,
  "model_kind": "universal",
  "degraded": false,
  "hint_enabled": true
}
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `word_id` | string | 已提交的词 |
| `rating` | string | `self_eval` 映射后的评分（`again/hard/good`） |
| `next_review_at` | string | 下次复习：用户本地时区的次日零点（UTC 表示）；即使降级也相同 |
| `next_index`、`cursor` | integer | 提交成功后新的 cursor，两者相等 |
| `total` | integer | 当日词包总词数 |
| `done` | boolean | `cursor >= total` |
| `model_kind` | string | 成功时用 train 返回的模型种类；降级时用设置值（缺省 `universal`） |
| `degraded` | boolean | train compute 失败/超时/重试耗尽而为 true：不本地算 FSRS，新词仍记 `learning`，stability/difficulty 为 null，仍推进 cursor 并写一条复习记录 |
| `hint_enabled` | boolean | user-service 设置 `hint_enabled`，供下一张新词卡片展示 |

- **只接受当前 cursor 指向、且 `user_words` 无任何记录的新词**。成功同一事务写 `user_words`（learning、首评计数 1、`initial_self_eval` 为原始自评）、追加 `review_records`（`state_before=null`、`state_after=learning`、`scheduled_days=0`）并 `cursor+1`。compute 在事务外调用，事务内重验 cursor/无记录，冲突不留半条。
- 首评失败重试不是幂等成功：第一次已提交后的重放会 409（该词已有记录/游标已变化），请重新取 `/session/new` 或 `/state/{word_id}`。

错误：`word_id` / `self_eval` 非法 → 400 + 10001；今天还没有 draw → **409 + 10002**（先调 `/today`、`/session/new` 或 `/draw`）；新词已全部处理、不是当前 cursor、该词已有记录、并发状态变化 → 409 + 50001。设置失败 → 502。compute 失败不会报错而是 `degraded:true`。

### 4.3 `GET /srs/session/review` —— 当前到期复习词

无查询参数；每次实时查 `user_words` 中已学、未跳过、`next_review_at <= now` 的词，按 `next_review_at ASC, word_id ASC`。不要求当前词的 draw 有剩余，也不使用/不校验 cursor。

**响应 `data`**：

```json
{
  "kind": "review",
  "total": 3,
  "returned": 2,
  "limit": 500,
  "words": [
    { "word_id": "w_00000041", "index": 0 },
    { "word_id": "w_00000055", "index": 1 }
  ]
}
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `kind` | string | 固定 `review` |
| `total` | integer | 此刻到期的总数（可能大于返回条数） |
| `returned` | integer | 本次 `words.length` |
| `limit` | integer | 单次硬上限 500 |
| `words[]` | object[] | 前 `min(total, 500)` 条；`index` 是本次列表的零基下标；不含 `freq_band`，也不返回 `cursor`/`done` |

超过 500 时本次只给前 500；提交其中一些后，下一次 GET 会按最新到期状态重取。错误仅鉴权/数据库类，无请求参数或业务状态变更。

### 4.4 `POST /srs/session/review/submit` —— 提交复习评分

```json
{ "word_id": "w_00000041", "rating": "good", "hint_level": "none" }
```

| 字段 | 必填 | 说明 |
|---|---|---|
| `word_id` | 是 | `w_…`，必须是已学、未跳过、已到期的词 |
| `rating` | 是 | 用户原始评分：`again` / `hard` / `good` / `easy` |
| `hint_level` | 否 | `none` / `l1` / `l2` / `l3`；缺省或空串按 `none`。传其它值 400 |

**提示后的生效评分**（同时用于调度和落库；原评分另存 `rating_input`，原 hint 另存 `hint_level`）：

| `rating` 原始输入 | `hint_level=none` | `hint_level=l1` 或 `l2` | `hint_level=l3` |
|---|---|---|---|
| `again` | `again` | `again` | `again` |
| `hard` | `hard` | `hard` | `again` |
| `good` | `good` | `hard` | `again` |
| `easy` | `easy` | `hard` | `again` |

**响应 `data`**（数值仅示意）：

```json
{
  "word_id": "w_00000041",
  "rating": "good",
  "rating_input": "good",
  "hint_level": "none",
  "interval_before": 1,
  "interval_after": 4,
  "next_review_at": "2026-12-20T16:00:00.000Z",
  "stability": 8.42,
  "difficulty": 4.95,
  "mastery": "familiar",
  "lapses": 1,
  "lapse_count": 1,
  "model_kind": "universal",
  "degraded": false,
  "remaining_due": 1,
  "done": false,
  "fsrs_state": "review",
  "review_count": 3
}
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `rating` | string | 按上表换算后的生效评分 |
| `rating_input` | string | 用户本次原始评分 |
| `hint_level` | string | 本次记录的实际 hint 档（已把缺省归一为 `none`） |
| `interval_before` | integer | 上次安排间隔：`last_review_at` 到 `next_review_at` 的本地日历天数 |
| `interval_after` | integer | 本次安排间隔天数（`scheduled_days`）；成功时 = train 返回的 `next_interval_days`，降级时 = `interval_before` |
| `next_review_at` | string | 成功：`interval_after < 1` 取次日零点，否则用户本地时区今日零点 + `interval_after` 天（UTC 表示）；降级：服务端 now UTC + 24h |
| `stability`、`difficulty` | number \| null | 更新后的 FSRS 数值；降级时保持提交前值（可能为 null） |
| `mastery` | string | 展示掌握度：`new` / `learning` / `familiar` / `mastered`。已学词当 `consecutive_correct_no_hint >= 3` 且 stability >= 30 → mastered；否则 stability >= 7 或连续数 >= 2 → familiar；否则 learning |
| `lapses`、`lapse_count` | integer | 同一计数的两个字段名（兼容）；生效评分 `again` 时 +1 |
| `model_kind` | string | 成功用 train 返回值；降级用设置值（取不到设置则 `universal`）；非 `universal/personalized` 归一为 universal |
| `degraded` | boolean | compute 失败降级为 true；详见下 |
| `remaining_due` | integer | 提交后统计当前用户仍到期的数量；统计失败时当前实现记 warning 并返回 0 |
| `done` | boolean | `remaining_due == 0` |
| `fsrs_state` | string | 本次提交后的状态：`learning` / `relearning` / `review` |
| `review_count` | integer | 累计复习提交次数（新词首评算 1）；本次提交后 +1 |

- **前置**：必须已学（`fsrs_state` 非空）、未跳过、`next_review_at <= now`、`last_review_at` 非空；否则 409 + 50001。提交同一词并发/重放时，后到者也会因状态已变化或不再到期得 409，不会重复写。
- **成功**：调用真实 train `compute`，提交生效评分、原 hint、elapsed（上次复习到现在的本地日差）、旧 stability/difficulty。成功则用返回的新 interval/stability/difficulty，`NextState` 更新状态：`review`/`relearning` + `again` → `relearning`，它们其它评分 → `review`；`learning` + `again` → `learning`，其它 → `review`。同一事务更新 `user_words` 并追加 `review_records`，全成或全不成。
- **降级**：compute 超时、网络错误、重试耗尽或返回异常 → 仍返回 200 且 `degraded:true`；不本地算 FSRS，不改 stability/difficulty，`interval_after=interval_before`，下次复习 now+24h；仍按生效评分更新状态、计数并落一条复习记录。
- 重复提交被拒不会产生第二条 `review_records`。前端收到 409 后应按 `/session/review` 重新取当前到期队列。

错误：`word_id` / `rating` / `hint_level` 非法 → 400 + 10001；未学/已跳过、未到期、状态不完整、状态已变化或并发冲突 → 409 + 50001。compute 失败是降级 200，不是 502。

## 5. 跳过、状态与连续天数

### 5.1 `POST /srs/skip/{word_id}` —— 跳过当前新词

无请求体。只可跳过当前 cursor 指向、尚无 `user_words` 记录的下一新词。成功在单个事务插入一行 only-skipped 的 `user_words`（`skipped_at` 有值，`fsrs_state` 为空）并把 cursor +1；**不写评分记录，不算已学**，但该词从此不进入候选（次日也不会再被抽到）。

**响应 `data`**：

```json
{ "word_id": "w_00000042", "status": "skipped", "cursor": 1, "done": false }
```

`cursor` 是更新后新值，`done = cursor >= total`。没有 `total` 字段。

错误：ID 非法 → 400 + 10001；还没抽词 → 409 + 10002（先调 `/today`、`/session/new` 或 `/draw`）；全部处理完、非当前 cursor、已有学习记录、并发游标变化 → 409 + 50001。成功后的重试通常得到 409，需先重新读取状态。

### 5.2 `GET /srs/state/{word_id}` —— 词的学习状态

无参数；不带 `book_id`。**不存在或仅跳过的词也返回 200，不返回 404**：

- 无记录：`mastery:"new"`，`fsrs_state` 等状态字段为 null / 0，`skipped_at:null`、`book_uid:null`。
- 仅跳过：仍 `mastery:"new"`、`fsrs_state:null`，但 `skipped_at` 和 `book_uid` 有值。

**已学词的响应 `data`**（数值仅示意）：

```json
{
  "word_id": "w_00000042",
  "fsrs_state": "review",
  "mastery": "familiar",
  "stability": 12.3,
  "difficulty": 4.8,
  "next_review_at": "2026-12-20T16:00:00.000Z",
  "last_reviewed_at": "2026-12-16T04:00:00.000Z",
  "last_result": "good",
  "lapses": 1,
  "lapse_count": 1,
  "review_count": 3,
  "consecutive_correct_no_hint": 2,
  "total_hints": 1,
  "skipped_at": null,
  "initial_self_eval": "known",
  "book_uid": "b_cet4_core"
}
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `word_id` | string | 词 ID |
| `fsrs_state` | string \| null | `learning` / `relearning` / `review`；无学习状态为 null |
| `mastery` | string | `new`（无记录/仅跳过）/ `learning` / `familiar` / `mastered`；口径同 §4.4 |
| `stability`、`difficulty` | number \| null | FSRS 数值；首评降级等未知时为 null，不用 0 冒充 |
| `next_review_at` | string \| null | 下次复习时间（UTC） |
| `last_reviewed_at` | string \| null | 最近一次提交（含新词首评）的服务端时间 |
| `last_result` | string \| null | 最近一次生效评分 `again/hard/good/easy` |
| `lapses`、`lapse_count` | integer | 同一失败计数（兼容别名） |
| `review_count` | integer | 累计提交次数，含首评 |
| `consecutive_correct_no_hint` | integer | 连续「无提示且生效评分 good/easy」的复习次数；否则清零 |
| `total_hints` | integer | 累计 `hint_level != none` 的复习次数 |
| `skipped_at` | string \| null | 仅跳过时有值 |
| `initial_self_eval` | string \| null | 新词首评原始自评 `unknown/vague/known`；后续复习不改 |
| `book_uid` | string \| null | 首次学习或跳过时所属词书 |

错误：`word_id` 非法 → 400 + 10001；合法但不存在的 ID 是 200（`mastery:new`）。

### 5.3 `GET /srs/streak` —— 连续学习天数

无参数。按用户时区 `X-User-TZ` 对 `review_records.reviewed_at` 的日期去重统计（新词首评也计入，跳过不计）。

**响应 `data`**：`{ "current": 3, "longest": 7, "active_today": true }`。

- `current`：若今天有复习则从今天连续往前数；否则若昨天有则从昨天往前数；否则 0。
- `longest`：全部历史里最长连续天数。
- `active_today`：今天（本地日界）是否至少有一条评分记录。

## 6. 生词本（已实现并部署）

按已批准的 [srs-notebook-设计稿](design/srs-notebook-设计稿.md) 实现；2026-12-16 经网关真实用户验收 69/69 通过，见 [docs/05 §1.13](../../docs/05-progress.md)。接口字段以 [docs/02 §4.2](../../docs/02-api-contract.md#42-生词本已实现并部署) 为准，本节是调用速查。

| 方法 | 路径 | 鉴权 |
|---|---|---|
| GET | `/srs/notebook?source=&page=&page_size=` | 用户 token |
| POST | `/srs/notebook/add` | 用户 token |
| DELETE | `/srs/notebook/{word_id}` | 用户 token |
| POST | `/srs/internal/notebook/add` | 服务 token + `srs:notebook:write`（仅 read-service） |

**GET `/srs/notebook`**：`source` 可选，仅接受 `srs` / `reading` / `manual`；`page` 默认 1、须为正整数；`page_size` 默认 20、范围 1–100。不合法的参数 → 400 + 10001。只返回 `removed_at IS NULL` 的当前收藏，`total` 是应用 source 过滤后的总数，不受当前页影响；超出末尾的页返回 200 + `items: []`（total 不变）。排序固定 `added_at DESC, word_uid DESC`。

```json
{ "items": [ { "word_id": "w_00000001", "source": "srs", "added_at": "2026-12-16T08:36:23.517Z" } ], "page": 1, "page_size": 20, "total": 1 }
```

**POST `/srs/notebook/add`**：body 必填 `word_id`（`^w_[0-9]{8}$`）和 `source`（`srs` / `reading` / `manual`）；非法 → 400 + 10001。身份只取已验签 token 的数值 `sub`，body 自报 `user_id` 被忽略。同一用户同一词只有一行：重复 add 无论原行是否已软删，都执行原子 upsert，更新 `source` 与 `added_at`、清空 `removed_at` 并返回同一行；因此重复 add 会刷新时间和来源（最后一次写入为准，不是严格幂等）。响应 `data`:

```json
{ "word_id": "w_00000001", "source": "srs", "added_at": "2026-12-16T08:36:23.517Z" }
```

**DELETE `/srs/notebook/{word_id}`**：软删除（只置 `removed_at`，不删行），响应 `{"word_id":"w_00000001","removed":true}`。合法 ID 即使原本未收藏或已删也返回 HTTP 200 + code 0（幂等成功；重复删除不会刷新原 `removed_at`）；路径 ID 非法 → 400 + 10001。v1 的“未收藏 40004”已作废。

**POST `/srs/internal/notebook/add`**（read-service 专用）：body 为 `{"user_id": 12, "word_id": "w_00000001", "source": "reading"}`；`user_id` 必须是正整数 JSON number（不是字符串），`word_id` 同上，`source` 只允许 `reading`，否则 400 + 10001。它执行与公开 add 相同的 upsert 并返回同一 shape。用户 token 调内部路由、服务 token 调公开路由、或 service token 无 `srs:notebook:write` → 403 + 30001。网关对 `/srs/internal/*` 保持 403/30001；内部调用走回环。read-service 已改用自身 ServiceTokenProvider 调此路由，响应仍为 `{added,failed,total,succeeded}`（部分失败保留），不再透传用户 Authorization。

**边界（D2/D6）**：生词本只做收藏；list/add/delete 都不会创建 `user_words` / `review_records` / `daily_draws`，不调 train，也不改变复习资格、连续天数或统计。不实现自动收集、批量送入复习或历史来源多行；原 P0 判定中“加入生词本→次日复习队列”的队列段仍未实现，需另立设计验收。

错误：无/非法 token → 401 + 20001；过期 → 401 + 20002；service token 用于用户路由或用户 token 用于内部路由/缺 scope → 403 + 30001；参数或 JSON 非法 → 400 + 10001；数据库失败 → 500 + 90001（不泄露 SQL）。响应永不返回自增 `id`、`user_id` 或 `removed_at`。

## 7. 内部接口

只接受带对应 scope 的服务 token，不接受用户 token。以下 `user_id` 是内部协议数值 ID，不从调用者 token 推导。只读只返回已学状态（`fsrs_state IS NOT NULL`），不含仅跳过行；不返回画像字段。

`StateItem`（§7.1、§7.2 共用）：

| 字段 | 类型 | 说明 |
|---|---|---|
| `word_id` | string | 词 ID |
| `mastery` | string \| null | 掌握度缓存 |
| `stability`、`difficulty` | number \| null | FSRS 数值 |
| `next_review_at` | string \| null | UTC ISO 时间 |
| `last_result` | string \| null | 最近生效评分 |
| `lapses` | integer | 失败计数（对应 `user_words.lapse_count`，无重复别名） |
| `fsrs_state` | string \| null | `learning` / `relearning` / `review` |
| `review_count` | integer | 累计提交次数 |

### 7.1 `POST /srs/internal/states/batch` —— 按 ID 批量查状态

鉴权：服务 token + `srs:states:read`。

```json
{ "user_id": 1, "word_ids": ["w_00000042", "w_00000041", "w_00000042"] }
```

**响应 `data`**：

```json
{ "states": [
  { "word_id": "w_00000042", "mastery": "familiar", "stability": 12.3, "difficulty": 4.8, "next_review_at": "2026-12-20T16:00:00.000Z", "last_result": "good", "lapses": 1, "fsrs_state": "review", "review_count": 3 },
  { "word_id": "w_00000041", "mastery": "learning", "stability": 1.2, "difficulty": 5.0, "next_review_at": "2026-12-16T16:00:00.000Z", "last_result": "again", "lapses": 0, "fsrs_state": "learning", "review_count": 1 }
] }
```

- `user_id` 必填正整数；`word_ids` 中每个都必须是合法 `w_…`，否则 400 + 10001。
- 先按首次出现**去重保序**，空集合 → `400` + `10001`；去重后默认上限 2000（`SRS_INTERNAL_BATCH_LIMIT`），超限 → `400` + `10003`，消息含上限和实际唯一数。
- `states` 按请求去重后的顺序，只含存在学习状态的行；不存在或仅跳过的 ID 直接省略（不报错、不占位，不是按请求 1:1 的数组）；没有命中返回 `{"states":[]}`。

### 7.2 `GET /srs/internal/states/{user_id}` —— 已弃用分页

鉴权：服务 token + `srs:states:read`。这是旧分页端点，**不再是按一组 ID 批量查询**；新代码请用 §7.1。

| 查询参数 | 必填 | 说明 |
|---|---|---|
| `page` | 否 | 默认 1；小于 1 按 1 处理；非整数 400 |
| `page_size` | 否 | 默认 500；小于 1 按 1 处理；超过 500（`SRS_INTERNAL_PAGE_SIZE`）截到上限；非整数 400 |

**响应 `data`**：`deprecated:true`、`deprecation_note:"改用 POST /srs/internal/states/batch"`、`states`（`StateItem[]`，按 `word_id ASC` 稳定排序）、`page`、`page_size`（实际生效大小的整数）、`total`（该用户所有已学状态总数）。例：`{ "deprecated": true, "deprecation_note": "改用 POST /srs/internal/states/batch", "states": [], "page": 1, "page_size": 500, "total": 0 }`。

路径 `user_id` 不是正整数 → 400 + 10001。

### 7.3 `GET /srs/internal/reviews/export` —— 训练数据导出

鉴权：服务 token + `srs:reviews:export`。只读本服务 `review_records`，一次导出一个用户，按 `reviewed_at` **闭区间**过滤并按 `(reviewed_at ASC, id ASC)` 稳定排序。

| 查询参数 | 必填 | 说明 |
|---|---|---|
| `user_id` | 是 | 正整数；缺失/非正数 400 + 10001 |
| `since` | 是 | 带时区的 ISO 8601 时间（RFC3339 可带小数秒）；下限含等于；缺失 400 |
| `until` | 否 | 同上，上限含等于；省略为无上限 |
| `page` | 否 | 默认 1；小于 1 按 1 处理；非整数 400 |
| `page_size` | 否 | 默认 1000，最大 1000；非正数或超限按默认/上限处理；非整数 400。响应回显实际 `page_size` |

**响应 `data`**（数值仅示意）：

```json
{
  "records": [
    {
      "word_id": "w_00000042",
      "rating": "good",
      "hint_level": "none",
      "reviewed_at": "2026-12-16T07:57:00.000Z",
      "interval_before": 1,
      "interval_after": 4,
      "stability_before": 2.3065,
      "stability_after": 8.42,
      "state_before": "learning",
      "state_after": "review",
      "difficulty_before": 5.1,
      "difficulty_after": 4.95,
      "elapsed_days": 1,
      "scheduled_days": 4,
      "model_kind": "universal",
      "fsrs_version": null
    }
  ],
  "page": 1,
  "page_size": 1000,
  "total": 1
}
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `word_id` | string | 词 ID |
| `rating` | string | 生效评分（已按 hint 规则换算） |
| `hint_level` | string | 原始提示档 `none/l1/l2/l3` |
| `reviewed_at` | string | 本次评分入库时间，UTC |
| `interval_before` | integer \| null | 提交前安排间隔（天）；首评没有，为 null |
| `interval_after` | integer \| null | 来自 `scheduled_days`，名字为兼容旧导出保留；与 `scheduled_days` 同值 |
| `stability_before`、`stability_after` | number \| null | 前/后稳定性；首评前值为 null，降级后值可为 null |
| `state_before` | string \| null | `learning` / `relearning` / `review`；新词首评为 null |
| `state_after` | string | 本次提交后的状态 |
| `difficulty_before`、`difficulty_after` | number \| null | 前/后难度；首评前值或降级后值可为 null |
| `elapsed_days` | integer \| null | 距上次复习的本地日历天数；首评为 null |
| `scheduled_days` | integer \| null | 成功为新间隔（天）；新词首评为 0；降级为 `interval_before` |
| `model_kind` | string | `universal` / `personalized` |
| `fsrs_version` | integer \| null | **当前恒为 null**：train 返回字符串 `params_version`，与 v2 的 smallint 无安全映射，不硬填、不把 0 冒充未知 |

**已知缺口**：`review_records`/baseline 没有 `degraded` 列，本导出也没有 `degraded` 字段；成功与降级记录目前无法从导出区分，训练侧不能假定可直接盲用全部样本。数据层解决方案待审批，srs 未私改表。白名单仅上述学习字段，不含画像。

## 8. 当前联调前提与已知阻塞

- **已部署 B 机（2026-12-16）**：PR #58 的 Go 实现以 systemd `srs-service.service` 运行在回环 `127.0.0.1:8003`，经网关 `/srs/*` 暴露用户路由；`/srs/internal/*` 在网关返回 403/30001。同日 word-service / train-service 上线并接入真实复习、抽词、查词链路。早期四服务真实链路验收见 [docs/05 §1.9](../../docs/05-progress.md)（当时生词本阻断）；生词本随后按获批设计实现、部署并经真实网关验收 69/69，见 [docs/05 §1.13](../../docs/05-progress.md)。按 D2/D6，生词本不进入复习队列，原 P0 第 2 条整条仍不能算通过。
- **user-service v2 已对齐并部署（2026-12-16）**：Go 设置服务接收 auth-service 签发、EdDSA/JWKS 验签的用户 token，读写 `current_book_uid`；旧 `users`、`current_book_id`、外键已按获批 migration 删除，SRS 仍不直连 `svc_user`。B 机经网关的 `POST /srs/books/b_cet4/join` 已用真实用户 token 写入，user-service 内部 service token 读回一致，同一用户 `GET /users/me/settings` 看到 `current_book_uid=b_cet4`；临时账号/会话/设置已清理。
- **生词本已实现但仅收藏**：见 §6 与 [生词本设计稿](design/srs-notebook-设计稿.md)；4 条路由不再 501，2026-12-16 网关验收 69/69 通过。D2/D6 的复习队列边界见 [docs/05 §1.13](../../docs/05-progress.md)。
- **降级样本导出缺口**与 `fsrs_version` 恒 null：见 §7.3，等数据层确认。