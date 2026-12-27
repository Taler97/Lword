# word-service API 文档

> 给**调用方**看的：从哪儿取、传什么、拿回什么。不涉及内部怎么算。
> 字段以本文件为准（与代码同步）；跨服务字段的权威口径仍是 [docs/core/02-api-contract.md](../../docs/core/02-api-contract.md) §3，两者冲突时以契约为准、以 issue 报告。

- 版本：P0（2026-12-15 实现，随 PR #52 合并进 `main`）
- 前缀：`/words`；默认端口 `3002`（`PORT` 可改）
- 内容：词条详情、搜索、词形归一、批量取词、关系、例句

## 0. 快速上手

```bash
# 用户 token（前端拿词条详情）
curl -s "http://127.0.0.1:3002/words/w_00000042" \
  -H "Authorization: Bearer <access_token>"

# 服务 token（read-service 归一一个词形）
curl -s "http://127.0.0.1:3002/words/internal/normalize?form=running" \
  -H "Authorization: Bearer <service_token>"
```

所有响应都是统一信封：

```json
{ "code": 0, "message": "ok", "data": { } }
```

成功 `code = 0`；失败 `code ≠ 0`，`data = null`，可能多一个 `details`。

## 1. 鉴权

| 接口组 | 需要的 token | 说明 |
|---|---|---|
| `/words/{word_id}`、`/words/search` | **用户** access token（`token_use="user"`） | auth-service 签发，本服务只验 JWKS 签名 + iss/aud，无本地旁路 |
| `/words/internal/*` | **服务** token（`token_use="service"`）且带 scope `word:internal:read` | 服务之间调用，不带用户身份 |

- 头：`Authorization: Bearer <token>`，缺失/格式错 → `401` + `20001`
- 用错 token 类型 → `403` + `30001`；service token 缺 scope → `403` + `30001`（消息 `missing scope word:internal:read`）
- 本服务**不接受** `X-User-Id` / `X-Internal-Token` 之类的旁路头（[02 §0.1](../../docs/core/02-api-contract.md)）

## 2. 接口一览

| # | 方法 | 路径 | 用途 | 鉴权 |
|---|---|---|---|---|
| 1 | GET | `/words/{word_id}` | 词条详情 | 用户 |
| 2 | GET | `/words/search` | 拼写/前缀/模糊搜索 | 用户 |
| 3 | GET | `/words/internal/normalize` | 词形 → 词元（多候选消歧） | 服务 |
| 4 | GET | `/words/internal/by-lemma/{lemma}` | 词元 → 词条 ID | 服务 |
| 5 | GET | `/words/internal/relations/{word_id}` | 某词全部关系 | 服务 |
| 6 | GET | `/words/internal/examples/{word_id}` | 某词例句 | 服务 |
| 7 | POST | `/words/internal/batch` | 按一组 ID 批量取简版 | 服务 |
| 8 | GET | `/healthz`、`/readyz` | 存活 / 就绪（`/readyz` 探库） | 无 |

`word_id` 一律形如 **`w_00000042`**（`^w_\d{8}$`）。传其它形态 → `400` + `10001`。

## 3. `GET /words/{word_id}` —— 词条详情

**响应 `data`**（示例，数值仅示意）：

```json
{
  "word_id": "w_00000042",
  "lemma": "run",
  "entry_type": "word",
  "phonetic_uk": "/rʌn/",
  "phonetic_us": "/rʌn/",
  "audio_url": null,
  "freq_rank": 342,
  "freq_band": 2,
  "tags": ["cet4", "zk"],
  "senses": [
    { "no": 1, "kind": "sense", "pos": "v", "zh": "跑；奔跑", "en": "to move quickly", "needs_review": false },
    { "no": 2, "pos": "n", "zh": "一次跑步" }
  ],
  "examples": {
    "by_sense": {
      "1": [
        { "example_id": "e_00001234", "sentence_en": "She runs every morning.", "sentence_zh": "她每天早上跑步。", "source": "oalecd", "is_pair": true, "audio_url": null }
      ]
    },
    "word_level": []
  },
  "forms": [
    { "form": "runs", "type": "3sg" },
    { "form": "running", "type": "ing" },
    { "form": "ran", "type": "past" }
  ],
  "root": null,
  "relations": {
    "synonyms": [
      { "word_id": "w_00001234", "lemma": "jog", "phonetic_uk": null, "pos": "v", "gloss_zh": "慢跑", "diff_tag": "程度", "diff_note": "jog 更慢，且有锻炼意味", "weight": 0.82, "confidence": 0.9 }
    ],
    "antonyms": [],
    "lookalikes": []
  },
  "updated_at": "2026-12-14T03:12:00.000Z"
}
```

字段说明：

| 字段 | 类型 | 说明 |
|---|---|---|
| `word_id` | string | `w_xxxxxxxx` |
| `lemma` | string | 词元（原形） |
| `entry_type` | string | 词条类型（`word` 等，原样透传） |
| `phonetic_uk` / `phonetic_us` | string \| null | 音标，缺失为 `null` |
| `audio_url` | string \| null | 音频，P0 多为 `null` |
| `freq_rank` / `freq_band` | number \| null | 词频排名 / 频段（1 最高频），缺失 `null` |
| `tags` | string[] | 考试/词书标签，坏数据容错为空数组 |
| `senses` | object[] | 义项，按 `no` 升序；字段 `no/pos/zh/en/kind/domain/...` 原样透传 |
| `examples.by_sense` | Record<string, Example[]> | 键是义项 `no` 的字符串；**每组最多 5 条** |
| `examples.word_level` | Example[] | 不分义项的例句，最多 5 条 |
| `forms` | `{form,type}[]` | 词形变化；**不含词元自身**；`type` 可能为 `null` |
| `root` | object \| null | 只有切词完成（`root_status=done`）才有；否则 `null`，不编造 |
| `relations` | `{synonyms,antonyms,lookalikes}` | 每组内按 `weight` 降序；`diff_*` 是可选的辨析说明 |
| `updated_at` | string | ISO8601 UTC |

- 缓存头：`ETag`（内容哈希）、`Cache-Control: private, max-age=60`；带 `If-None-Match` 命中回 **`304`**（无响应体）
- 不存在 → `404` + `40401`（`data=null`）

## 4. `GET /words/search` —— 搜索

| 参数 | 必填 | 说明 |
|---|---|---|
| `q` | ✅ | 拼写 / 前缀 / 模糊 |
| `page` | — | 从 1 开始，默认 `1` |
| `page_size` | — | 默认 `20`，上限 `100` |

```bash
curl -s "http://127.0.0.1:3002/words/search?q=run&page=1&page_size=20" -H "Authorization: Bearer <user_token>"
```

**响应 `data`**：

```json
{
  "items": [
    { "word_id": "w_00000042", "lemma": "run", "phonetic_uk": "/rʌn/", "phonetic_us": "/rʌn/", "pos": "v", "gloss_zh": "跑；奔跑" }
  ],
  "page": 1,
  "page_size": 20,
  "total": 7
}
```

- `items[]` 是 **WordRef**（简版）：`word_id/lemma/phonetic_uk/phonetic_us/pos/gloss_zh`；`pos`/`gloss_zh` 取自第一个义项，没有就是 `null`
- `total` 是命中总数（用于分页），不受 `page_size` 截断
- `q` 缺失 → `400` + `10001`；`page<1` 或 `page_size` 不在 `1..100` → `400` + `10001`

## 5. `GET /words/internal/normalize` —— 词形归一

阅读算生词率的主力接口。

| 参数 | 必填 | 说明 |
|---|---|---|
| `form` | ✅ | 词形（`running`、`ran`、`Run.` 都行，内部会归一） |

```bash
curl -s "http://127.0.0.1:3002/words/internal/normalize?form=running" -H "Authorization: Bearer <service_token>"
```

**响应 `data`**：

```json
{
  "form": "running",
  "best": { "word_id": "w_00000042", "lemma": "run", "hit": "form", "form_type": "ing" },
  "ambiguous": false,
  "truncated": false,
  "matched": [
    { "word_id": "w_00000042", "lemma": "run", "hit": "form", "form_type": "ing", "freq_band": 2, "freq_rank": 342, "is_lemma": false }
  ]
}
```

| 字段 | 说明 |
|---|---|
| `form` | 归一后的查询形态 |
| `best` | 最佳候选；**没有候选时为 `null`**（该词形不在词库里） |
| `best.hit` | `lemma`（直接命中词元）/ `form`（命中变形） |
| `ambiguous` | 前两名 `freq_band` 相同才算歧义——`true` 时调用方应把全部 `matched` 交给用户选 |
| `truncated` | 候选超过 10 条被截断 |
| `matched` | 最多 **10** 条，已按「词元优先 → 频段」排序；`is_lemma = (hit === "lemma")` |

**调用建议**：`best` 为 `null` 就是 **OOV**，按你们的 OOV 口径处理；不要用 `lemma` 字符串再查一次，`best.word_id` 直接就能拿去查状态。

## 6. `GET /words/internal/by-lemma/{lemma}` —— 词元 → 词条

```bash
curl -s "http://127.0.0.1:3002/words/internal/by-lemma/run" -H "Authorization: Bearer <service_token>"
```

```json
{ "word_id": "w_00000042", "lemma": "run", "entry_type": "word" }
```

不存在 → `404` + `40401`。**只给词元**（`running` 这种变形请先走 `/normalize`）。

## 7. `GET /words/internal/relations/{word_id}` —— 关系

```json
{
  "synonyms":   [ { "word_id": "w_00001234", "lemma": "jog", "phonetic_uk": null, "pos": "v", "gloss_zh": "慢跑", "diff_tag": "程度", "diff_note": "…", "weight": 0.82, "confidence": 0.9 } ],
  "antonyms":   [],
  "lookalikes": []
}
```

- `data` **就是分组对象本身**（不裹 `word_id`）
- 词不存在 → `404` + `40401`；同一关联词重复只保留一条

## 8. `GET /words/internal/examples/{word_id}` —— 例句

```json
{
  "by_sense": { "1": [ { "example_id": "e_00001234", "sentence_en": "…", "sentence_zh": "…", "source": "oalecd", "is_pair": true, "audio_url": null } ] },
  "word_level": []
}
```

- 每组最多 5 条；`data` 是分组对象本身
- 词不存在 → `404` + `40401`

## 9. `POST /words/internal/batch` —— 批量取简版

```bash
curl -s -X POST "http://127.0.0.1:3002/words/internal/batch" \
  -H "Authorization: Bearer <service_token>" \
  -H "Content-Type: application/json" \
  -d '{"word_ids":["w_00000042","w_00001234"]}'
```

**请求体**：`{ "word_ids": string[] }`

- 自动去重；去重后 **1..100** 条，超了 → `400` + `10002`
- 元素形态不合法（不是 `w_\d{8}`）→ `400` + `10001`，`details.invalid` 给前 10 个坏值

**响应**：

```json
{
  "items": [
    { "word_id": "w_00000042", "lemma": "run", "phonetic_uk": "/rʌn/", "phonetic_us": "/rʌn/", "pos": "v", "gloss_zh": "跑；奔跑", "freq_band": 1, "freq_rank": 120 }
  ],
  "missing": ["w_00001234"]
}
```

- `items[]` 是 WordRef，并附加 `freq_band` / `freq_rank`（number \| null，供 srs 分层抽词使用），**顺序跟随请求**（去重后）
- `missing[]` 是查不到的 ID；**没有不存在的词也返回空数组**，不要用 `items.length < 请求数` 判断

## 10. 错误码

| code | HTTP | 含义 | 调用方怎么办 |
|---|---|---|---|
| `0` | 200/304 | 成功（304 表示 ETag 未变） | — |
| `10001` | 400 | 参数不合法（`word_id`/`form`/`q`/`page`/`page_size`/批量元素） | 修参数，别重试 |
| `10002` | 400 | 批量超过 100 条 | 分片，每片 ≤100 |
| `20001` | 401 | 没带 token / token 无效或过期 | 换 token |
| `20005` | 429 | 进程内限流（默认 60 RPS、在途 200） | 退避重试 |
| `30001` | 403 | token 类型不对 / service token 缺 `word:internal:read` | 换正确 token 或补 scope |
| `40401` | 404 | 词/词元不存在 | 当 OOV 处理 |
| `90001` | 500 | 未分类异常（`message` 里有 `request_id`，日志可查） | 报障时带上 request_id |
| `90002` | 503 | 数据库不可用（`/readyz` 也会 503） | 降级/重试 |

错误体形态：

```json
{ "code": 40401, "message": "word not found", "data": null }
```

参数类错误可能带 `details`（如 `{"field":"word_id"}`、`{"invalid":["123"]}`）。

## 11. 调用方速查（谁该用什么）

| 调用方 | 场景 | 用哪个 |
|---|---|---|
| read-service | 算生词率：词形 → 词元、判断 OOV | `GET /internal/normalize`（取 `best` / `matched`） |
| read-service | 卡片渲染、批量取简版 | `POST /internal/batch`（≤100/片） |
| read-service | 阅读页点词看释义 | 前端直接打 `GET /words/{word_id}`（用户 token） |
| srs-service | 复习卡片取词条 | `POST /internal/batch` |
| srs-service | 归一用户输入 | `GET /internal/normalize` |
| 前端 | 搜索框 | `GET /words/search` |

## 12. 运维接口

| 接口 | 响应 `data` | 用途 |
|---|---|---|
| `GET /healthz` | `{"status":"ok","uptime_s":123}` | 存活探针（不探库） |
| `GET /readyz` | `{"status":"ready","db":"up"}` | 就绪探针；库不通回 `503` + `90002` |
