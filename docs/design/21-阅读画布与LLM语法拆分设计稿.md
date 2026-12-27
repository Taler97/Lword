# 21 · 阅读画布与 LLM 语法拆分设计稿

> 状态：**设计 PR #73 已合并（2026-12-17）**。后续阅读页重设计见 [29](29-阅读页重设计-单图拆句与点词即查.md)。原文（2026-12-17 阅读画布 / 语法拆分讨论）如下，设计时“待评审”等措辞为历史：三层画布模型、LLM 语法拆分的**数据怎么传、怎么存、长什么样**，以及**用户怎么用**。
> 相关：[PRD](../core/00-PRD.md) §4.4–4.5、[接口契约](../core/02-api-contract.md) §6.5（现有画布）、[数据库设计](../core/03-db-schema.md) §5.2。
>
> **本稿改掉三处旧说法**：PRD §4.5 的「按句触发、句子成分树」→「按选区（整句或整段）触发、扁平标签」；「结果按句缓存」→「按文本内容 + 解析版本缓存，并按用户 × 文章保存」；[接口契约](../core/02-api-contract.md) §6.8 的 `POST .../sentences/{idx}/parse` 占位与 `sentence_parse_cache` 不再沿用。评审通过后再同步这些文档。

> **仓库更正（2026-12-23）**：Reader SPA 位于独立前端仓库 [retain-the-word-frontend 的 reader/](https://github.com/Taler97/retain-the-word-frontend/tree/main/reader)，不在本后端仓库。原稿写于 2026-12-17 的「仓库当前没有前端源码」只指当时查看的后端仓库；实现从一开始就应放独立前端仓库的 `reader/`。

## 0. 元信息

| 项 | 值 |
|---|---|
| 主题 | 阅读画布的三层标注；LLM 语法拆分的数据链路、数据体与用户视角 |
| 作者 | lead（阅读画布讨论整理） |
| 日期 | 2026-12-17 |
| 范围 | 跨服务：新建前端阅读画布 SPA + `read-service`；不改 auth / user / srs，不新建后端服务 |
| 状态 | 设计 PR #73 已合并（2026-12-17）；后续阅读页重设计见 29 |
| 依据基线 | `main` `66eeef3` |

## 1. 要解决什么问题

- 阅读画布 P0 已有用户标注：[接口契约](../core/02-api-contract.md) §6.5 的 `user_article_canvases` 按「用户 × 文章」整包保存 `annotations.items`，带 `canvas_version` 乐观锁。
- LLM 语法拆分目前只有占位：`POST /read/articles/{article_uid}/sentences/{idx}/parse` 和 `sentence_parse_cache(article_id, sentence_idx)`，尚未实现。它假设「按文章里的句子编号解析」，和用户要的「选中一段文本 → 前端把文本发后端 → 后端单次调用 LLM → 前端渲染」不是一条链路。
- 两者生命周期不同：用户标注由用户反复改、存画布、参与乐观锁；LLM 标注是派生结果，只读，要能按文章保留。混进同一个 `annotations.items` 会共用 2000 条 / 256KB 上限，画布保存或 409 时要连 LLM 层一起传，用户也可能误删 AI 标签。
- 第一版只要「每段词、短句或从句一个标签 + 字符起止」的扁平结果和中文翻译；**不要**成分树、不要层级、不要短语。

**目标**：

- L0 正文永远只有一份干净文本。
- L1 用户标注沿用现有画布，不动。
- L2 LLM 标注独立于画布存储；重开文章直接恢复，不用重新拆。
- 一次拆分 = 选一整句或一整段 → 只传这段文本 → 后端一次无状态、无记忆的 LLM 调用 → 前端按字符区间叠层。

## 2. 方案

### 2.1 三层模型：一层正文，两层叠上去的标注

| 层 | 是什么 | 谁产生 / 修改 | 存在哪里 | 显示在哪里 |
|---|---|---|---|---|
| **L0 正文** | 文章正文 | 文章导入时已有；标注不改它 | `articles` 的现有正文 body | 只渲染一份纯文本 |
| **L1 用户标注** | 高亮、下划线、圈选、便签、连线、画笔（现有画布） | 用户编辑、整包保存 | `user_article_canvases`，走现有 `/canvas` 接口 | L0 上的「用户标注层」 |
| **L2 LLM 语法标注** | 中文翻译 + 扁平 `labels` | 选文本触发，LLM 生成；只读 | 新增 `user_article_grammar_items`；结果另有共享缓存 | L0 上的「AI 语法标注层」 |

- **三层是叠层，不是三份正文。** 正文只出现一次；L1、L2 都是锚在 L0 同一段文字坐标上的覆盖层，可在同一句话上同时出现。
- **L1 / L2 各自独立显隐。** 各自可关可开；这是前端显隐，不改数据。
- **数据必须分开。** L2 的 `labels` 永远不写进 `canvas.annotations.items`，不占 2000 条和 256KB 额度，不参与 `canvas_version` / 409；改 L2 不改变画布版本，保存 L1 也不碰 L2。
- L1 沿用现有契约和实现，本稿不改。L2 对用户只读：不能像编辑用户标注那样改 AI 标签；要换就重新拆或清除这个选区。
- L1 的坐标是「段 → 句 → 句内字符」。L2 的 `anchor` 是它的扩展：可跨句，表示一整句或一整段，见 §2.3。

### 2.2 数据链路

#### 打开文章

```text
L0  文章正文（既有 article 详情）───────────────────────┐
L1  GET /read/articles/{article_uid}/canvas  ── 用户标注 + 画布版本
L2  GET /read/articles/{article_uid}/grammar ── LLM 标注层
                                                        │
                                          正文只渲染一次；L1、L2 各自叠层
```

1. 读既有文章详情，拿原文 body（`paragraphs[].sentences[].text`）。这是唯一的 L0。
2. 同时读 L1 的既有画布接口和 L2 的新接口。两接口互不依赖；`grammar` 失败不能阻断阅读和 L1 的画布加载。
3. 对 L2 的每条 `item`：用 `anchor` 从当前正文取得文本，校验 `text_hash` 和当前 `parser_version`。通过就按 `anchor` 把标签叠到 L2；不通过（正文变了或版本旧了）就不显示错位标签，提示「旧拆分已失效，请重新拆分」。
4. 打开页面不自动调用 LLM。有有效 L2 就直接显示；没有就等用户选中。
5. 用户单独关闭 L1 或 L2 只是前端显隐，不改数据。

#### 用户选中 → 拆分 → 保存

1. 用户在 L0 划选。前端把选区**扩展为一整句或一整段**（以文章 body 的 sentence 边界为准）；不支持任意半句、跨多段。跨多段选择提示按段选。
2. 前端从 body 原样取得这个选区的 `text` 和 `anchor`，不补空格、不 trim、不改大小写。
3. 发请求：

```http
POST /read/articles/{article_uid}/grammar/parse
{"text": "...", "anchor": {"start": {...}, "end": {...}}}
```

4. `read-service` 校验：token 身份、`article_uid` 可访问；`anchor` 在位、`start < end`；按 `anchor` 从正文重建的文本与 `text` 逐字符一致；长度在上限内（§2.3）。**LLM 只吃这段 `text`**，不拿全文、不吃用户标注、不带对话历史。
5. 计算 `text_hash = SHA-256(text 的 UTF-8 字节)`，带上服务端常量 `parser_version` 查共享缓存 `grammar_parse_cache`：
   - **命中** → 直接用缓存的 `translation_zh` + `labels`，不再调 LLM。
   - **未命中** → 做**一次**无状态、无记忆的 LLM 调用，要求严格 JSON。通过服务端校验后才写入缓存。
6. 成功后，在一个事务里写用户的 L2：同一 `user_id + article_id` 下，与新区间**有交叠的旧 item 删掉**，写入/覆盖新 item（同选区重拆 = 覆盖）。其他不相交的选区保留。失败时旧数据原样保留。
7. 返回整层（与 GET 同形）；前端用 `anchor` 把相对 `text` 的 `start/end` 换到文章原文坐标，叠到 L2，并显示中文翻译。

```text
用户选区 ─ text + anchor ─▶ POST .../grammar/parse
                                  │ 校验 anchor / text / 长度
                                  ├─ 缓存命中 ──────────────────────────┐
                                  │ 未命中                               │
                                  ▼                                      │
                  LLM 单次调用（只有这段 text）─ JSON ─ 校验               │
                                  │                                      │
                         写 grammar_parse_cache ─────────────────────────┤
                             事务替换 L2 相交 item → 返回整层 ────────────┘
                                                                         ▼
                                                前端换算坐标 + L2 叠层 + 翻译
```

#### 重新打开、重拆、清除、失效

- **重开文章**：`GET .../grammar` 取已保存 L2，不调用 LLM。原文没变、版本没变、`text_hash` 验证通过 → 直接画。
- **重拆同一选区**：同 `text_hash + parser_version` 通常命中缓存，结果相同；覆盖同一个 item。
- **清除这段**：`DELETE /read/articles/{article_uid}/grammar/items/{item_id}` 只删该用户这条 L2；不动 L1，也不动共享缓存。
- **原文变化**：`anchor` 对不上或 `text_hash` 不一致 → 不叠旧标签，提示重新拆；不自动调 LLM。
- **版本变化**：`parser_version` 不一致的旧 item 保留在库，但不再作为当前结果显示；重新拆时才会生成新版本结果。

#### 缓存、版本与超时

- `parser_version` 是服务端常量（示例 `grammar-v1`），一次绑定「标签词表 + 输出结构 + prompt + 模型」。任一变化必须换新值；旧缓存不再命中，旧 item 视为过期。
- `grammar_parse_cache` 按 `(text_hash, parser_version)` 唯一，**不按 user_id 分**：同文本可跨用户复用。未命中才会产生模型成本。v1 不设过期时间。
- 用户 item **自己保存一份完整结果**，不是只存缓存键：清缓存 / 换版本不会让已保存的标注凭空消失。
- `text_hash`、`parser_version` 由服务端计算/给出，客户端不能传。
- **超时**：v1 走同步请求，不建任务表、不排队。`read-service` 现在的 5s 通用 request timeout 会在 LLM 返回前截断这条路由，所以**只给这条路由设 25s**；网关保持 30s；前端显示「拆分中」。超时或任何失败不改旧数据，用户可手动重试。
- 同一时刻前端只允许一个 `parse` 在跑（按钮置灰）。服务端用缓存唯一键兜底；v1 不保证高并发下只花一次模型调用。
- 错误口径：锚点/文本不一致 → `400 / 10001`；超出长度/标签上限 → `400 / 10002`；LLM 失败或输出校验失败 → 新增 `502 / 90004 grammar_parse_failed`。实现时补进接口契约。

#### 接口清单（v1）

| 动作 | 接口 | 成功 `data` |
|---|---|---|
| 读 L2 | `GET /read/articles/{article_uid}/grammar` | `{"version":1, "parser_version":"grammar-v1", "items":[GrammarItem]}` |
| 拆一个选区并保存 | `POST /read/articles/{article_uid}/grammar/parse`，body `{text, anchor}` | 同 GET 的整层结构（写后状态） |
| 清除一个选区 | `DELETE /read/articles/{article_uid}/grammar/items/{item_id}` | 同 GET 的整层结构（删后状态） |

全部走现有用户 token 鉴权、统一响应信封。旧 `POST .../sentences/{idx}/parse` 不再恢复（它从未实现）。

### 2.3 数据体

#### 锚点：`anchor`

```json
{
  "anchor": {
    "start": { "para_idx": 0, "sentence_idx": 0, "offset": 0 },
    "end":   { "para_idx": 0, "sentence_idx": 0, "offset": 35 }
  }
}
```

- `para_idx` 从 0 开始的段落序号；`sentence_idx` 是该段内从 0 开始的句序号；`offset` 是该句 `text` 内从 0 开始的位置。
- 单位与现有 L1 一致：**UTF-16 code unit，即 JavaScript `string.length` 的下标**。`offset` 合法范围 `0..sentence.text.length`；`start` 是第一个字符，`end` 是这个区间后面的那个位置（左闭右开）。
- 文本位置按 `(para_idx, sentence_idx, offset)` 的阅读顺序比较，要求 `start < end`。整句 = 句子开头到句末；整段 = 第一句开头到该段最后一句末尾。也可以跨句，因此能把整段表示为一个 anchor。
- `text` 必须等于按 `anchor` 从当前 body 逐句拼起来的原文（不额外插空格）。不依赖文章级的句编号，也没有全文绝对偏移。
- 越界、`start >= end`、指向不存在句、与 `text` 不一致 → `10001`。

#### `GrammarItem`：L2 一项的样子

| 字段 | 类型 | 说明 |
|---|---|---|
| `item_id` | string | 对外用的稳定标识；`DELETE` 用。不是自增 bigint |
| `anchor` | object | 上面的锚点，原样回显请求 |
| `text_hash` | string | 64 位小写十六进制 SHA-256 |
| `parser_version` | string | 如 `grammar-v1` |
| `translation_zh` | string | 这一段的中文翻译 |
| `labels` | array | 扁平标签，见下 |

`labels[]` 只有三个字段：

| 字段 | 类型 | 约束 |
|---|---|---|
| `tag` | string | **封闭词表**，见下 |
| `start` | int | `0 <= start < end <= text.length` |
| `end` | int | 左闭右开，相对本次提交的 `text`，不是文章坐标 |

**标签词表（v1，封闭）：**

| 类别 | 可选 `tag` |
|---|---|
| 句子成分 | `主语`、`谓语`、`宾语`、`定语`、`状语`、`补语`、`表语` |
| 系动词 | `系动词` |
| 从句 | `主语从句`、`宾语从句`、`表语从句`、`同位语从句`、`定语从句`、`状语从句` |

规则：

- 一个 span 只能有一个 tag。不同 span 可以嵌套/包含，但不能交叉（如 `[0,5)` 与 `[4,8)` 非法）。没有 `parent`、`depth` 或树字段；包含关系从区间推导。
- 不设通用 `从句` 标签；用具体从句名。从句 span **包含 who / that 等引导词**；从句本身不再在同一区间重复标 `定语` / `宾语` / `表语` 等，从句内部照样标成分。
- 用 `系动词` 标 was 等；它不再标 `谓语`。谓语动词（如 saw、fished）不重复标成宾语/表语。主语 + 谓语 + 宾语、主语 + 系动词 + 表语是两类基本句式。
- 谓语 / 系动词的 span 包含整串助动词 / 情态动词，如 `has been used`、`will go`。
- **没有 `短语` 分类，也没有 `从句` 这个通用 tag。** 不给 phrase 打标签。
- 边界在词 / 标点边界，不能切半个英文单词；`text.slice(start, end)` 必须非空且有非空白字符。不是所有字符都必须被标（没标到是允许的）。`labels` 数组顺序不表达层级。

**完整例子**（原文就是下面这个 35 字符的段落首句，`text_hash` 是真实的 SHA-256）：

```json
{
  "item_id": "g_0001",
  "anchor": {
    "start": { "para_idx": 0, "sentence_idx": 0, "offset": 0 },
    "end":   { "para_idx": 0, "sentence_idx": 0, "offset": 35 }
  },
  "text_hash": "a571af96b2f4b5dfa76ac9044645ec85cc6160041e7b0f18e4c01bfe96e71b6e",
  "parser_version": "grammar-v1",
  "translation_zh": "他是个独自钓鱼的老人。",
  "labels": [
    { "tag": "主语", "start": 0, "end": 2 },
    { "tag": "系动词", "start": 3, "end": 6 },
    { "tag": "表语", "start": 7, "end": 17 },
    { "tag": "定语", "start": 10, "end": 13 },
    { "tag": "定语从句", "start": 18, "end": 34 },
    { "tag": "主语", "start": 18, "end": 21 },
    { "tag": "谓语", "start": 22, "end": 28 },
    { "tag": "状语", "start": 29, "end": 34 }
  ]
}
```

读法：`He` 主语；`was` 系动词；`an old man` 表语（其中 `old` 是定语）；`who fished alone` 定语从句（含引导词 who；内部 `who` 主语、`fished` 谓语、`alone` 状语）。没有树；比如 `表语` 包含 `定语`，`定语从句` 包含 `主语`，都是区间包含关系。

#### 持久化：两张新表

**`grammar_parse_cache`（跨用户共享的结果缓存）**

| 字段 | 说明 |
|---|---|
| `text_hash` | 与 `parser_version` 组成唯一键 |
| `parser_version` | 同左 |
| `result_json` | `{translation_zh, labels}` |
| `created_at` | 创建时间 |

**`user_article_grammar_items`（每个用户每篇文章的 L2）**

| 字段 | 说明 |
|---|---|
| `id` | 内部 bigint 主键；不对外 |
| `item_id` | 对外的 string id（唯一） |
| `user_id` | 用户；不建跨库外键 |
| `article_id` | → `articles(id)`，文章删除时级联删除 |
| `anchor` | `jsonb`，上面的 anchor |
| `text_hash` | 同 item |
| `parser_version` | 同 item |
| `result_json` | `{translation_zh, labels}`，用户结果自存一份 |
| `created_at` / `updated_at` | 时间戳 |

- 唯一性：同 `(user_id, article_id)` 同 anchor（实现可用规范化后的 anchor 哈希）只留一条；`(user_id, article_id)` 建索引。
- 一次 `parse` 的写入：先得到合法结果 → 写 cache → 事务里删掉所有与新区间相交的这份用户 L2 → 插入新 item。交叠规则解决「先拆整段，再拆其中一句」：**后拆的选区替换与它相交的旧选区**，不相交的保留。
- cache 里 **不存 user_id / article_id**，也不重复存用户层元数据；用户 item 即使 cache 被清空也能独立显示。
- 旧 `sentence_parse_cache` 不再使用：它只有 `(article_id, sentence_idx)`，既不能存「选中 text」，也不能表示跨句选区。新流程不读它；实现时重建为新 cache 表，`user_article_canvases` 的列和表一概不改。
- 长度/数量上限（v1）：`text` 1–2000 UTF-16 code units；`labels` ≤ 200 条；`translation_zh` 非空。超限 `10002`。

### 2.4 用户视角怎么用

1. **打开文章。** 直接看 L0 干净正文。如果之前拆过，L2 会自动回来；之前的老用户标注 L1 照旧。页面上可以分别开关「我的标注」和「AI 语法拆分」，关掉只是隐藏，不删除。
2. **选一整句或一整段。** 在前端拖选，选区两边自动对齐到完整句子/段落（不是任意半句）；跨多段会提示重选。选中后点 **AI 语法拆分**。
3. **等待。** 显示「拆分中…」，按钮暂时置灰；这时不写任何 L1。超时/失败只提示重试，不会留下半截标签。
4. **看结果。** 翻译出现在选区旁的翻译卡片；文字上按区间出现 AI 标签（成分/从句名如「主语」「系动词」「表语」「定语从句」），可点某一标签看对应范围。只用区间包含表达层级，不显示树。结果上有「AI 生成」标识，和用户标注层区分开。
5. **接着读。** 未拆过的其他句子/段落可以继续拆；不相交的结果并存。如果拆的区域和已有 AI 结果相交，新的替换旧的（例如先拆整段、再拆其中一句，只保留后拆的一句结果；要整段就再拆整段）。
6. **不想要了。** 可以「清除这段 AI 拆分」；只去当前用户的这条 L2，不碰 L1 高亮，也不影响别人或以后的缓存。也可以单独把 AI 层隐藏，完全不删除。
7. **下次来。** 正文和词表版本没变就立即显示，不调 LLM；原文变了就提示旧拆分失效，点重新拆即可。

**v1 明确不做**：成分树 / `parent` / 任意嵌套层级；短语分类；任意半句、跨多段选区；整篇文章自动拆；对话式追问 / 历史记忆；用户手动改 AI 标签；反馈按钮（PRD 的「可反馈」尚未设计，不混进本稿）；异步任务 / 后台队列。

### 2.5 技术栈与实现边界

技术栈已选定：前端 **React + TypeScript + Vite** 的响应式 Web SPA；后端继续用 `read-service` 的现有 TypeScript / Node.js 栈。当时本后端仓库没有前端源码，本次在独立前端仓库 `retain-the-word-frontend` 的 `reader/` 从零新增前端应用；不新建后端服务。

| 范围 | 选定与界线 |
|---|---|
| 前端应用 | React + TypeScript + Vite，响应式 Web SPA。 |
| L0 正文与叠层 | L0 用 DOM 文本节点，保留原生选区、键盘和复制；L1、L2 各自独立覆盖层。字符区间用 `Range.getClientRects()` 定位，SVG 负责框、连线、画笔等图形；不用 Canvas 2D 重画正文。 |
| 画布交互 | 平移 / 缩放用 CSS `transform`；文本用浏览器原生 `Selection` / `Range`，不自绘文字选择。窗口大小、字体或布局变化后用 `ResizeObserver` 等重新定位；保存 anchor，不保存像素坐标。 |
| 前端测试 | Vitest + Testing Library；选区、缩放、保存链路由 Playwright 覆盖。 |
| 后端 | 复用 `read-service`：Node.js ≥22.11、TypeScript 5.7、Fastify 5、zod、Kysely、PostgreSQL；在服务内新增 LLM 适配器，用 Node 22 内置 `fetch` 调模型。 |
| 不新增 | 不新建后端服务，不引 Redis / 队列；不用 Excalidraw / Konva 等画布引擎，不用 Canvas 2D 渲染正文。UI 组件库和全局状态库 v1 不预设，确需引入时另评审。 |
| LLM 待定 | 模型供应商、具体模型和预算尚未定，需在实现前定；模型标识与 prompt / schema 一起绑定 `parser_version`。key 只放部署配置或 `.local/`，不进仓库，也不下发到前端。 |

- 选型理由：DOM 文本能保留原生选区、键盘、复制和辅助技术；SVG 覆盖层适合按字符区间画不成整块矩形的标注。用 CSS `transform`、在布局变化后按 anchor 重算几何，就不用引入整块画布引擎，也不必把像素坐标入库。后端留在 `read-service`，用 Node 22 内置 `fetch` 就能接入模型，不必先引入 SDK、队列或新服务。
- 几何是派生结果：滚动、缩放、窗口变化或字体加载后，按 anchor 重算位置；像素位置不进入任何 API 数据。
- LLM 只在 `read-service` 调用。后端发给模型的只有选中的 `text`，不带全文、用户标注或对话历史。
- 模型未定不妨碍本稿评审；实现 PR 必须写清所选模型、部署配置项和调用超时，确保与 §2.2 的 25s 路由超时相容。

## 3. 影响面

| 维度 | 影响 |
|---|---|
| 表 / 列 | 新增 `grammar_parse_cache`、`user_article_grammar_items`；废除 `sentence_parse_cache`（旧表不可复用，新流程重建）；`user_article_canvases` 完全不动 |
| 接口 | 新增 GET grammar、POST grammar/parse、DELETE grammar item；移除 §6.8 的 parse 占位。旧占位从未实现，无兼容包袱。既有 `/canvas` 契约不变 |
| 后端代码 | `read-service` 新增 grammar 三接口、输入校验、LLM 适配器、缓存读写、事务替换和错误码，既有 `/canvas` 行为不变 |
| 前端代码 | 当时独立前端仓库没有 Reader 源码；在该仓库的 `reader/` 新建 React + TypeScript + Vite 的 Web SPA，做 L0 DOM 正文、选区 → anchor、L1 / L2 独立叠层与显隐、翻译卡片、拆分 / 清除交互和两层加载保存。目录 / 包名在实现 PR 定 |
| 依赖 | 前端引入 React、Vite、TypeScript 工具链及 Vitest / Testing Library / Playwright（dev）；不引画布引擎，UI / 状态库 v1 不引，确需引入时另评审。后端用 Node 22 内置 `fetch` 写 LLM 适配器，不引新的 LLM SDK；具体依赖和版本在实现 PR 锁定 |
| 网关 | 复用现有 `/read/` 代理，网关 30s 不变，不新增 CORS 规则 |
| 已存数据 | 没有旧解析数据要迁移。新表从空开始；不动任何 L1 / L0 数据 |
| 超时 | read-service 通用 5s 不变；仅 `grammar/parse` 路由调到 25s（网关 30s 不变） |
| 模型 / 配置 | 模型供应商、模型 ID、预算和部署配置项尚未定，实现前定；key 只进部署配置 / `.local/`，不进仓库，也不下发到前端。`parser_version` 覆盖模型、prompt 和输出 schema |
| 文档 | PRD §4.5 口径、02 的旧占位/新契约/错误码、03 的 §5.4 → 两新表、read-service 设计说明、05 进度看板；评审通过后同步 |
| 权限 / 隐私 | 现有用户 token 鉴权；发给模型的只有选中的 `text`；cache 不存 user_id，用户 L2 存 user_id + article_id。不输出 bigint 自增 ID |
| 测试 | `read-service` 新增单测和契约测试；前端新增 Vitest / Testing Library 组件测试，以及 Playwright 的选区、缩放、保存流程 |

实施前的硬前置：按 AGENTS §2，数据层改动须先在 `docs/core/05-progress.md` §3 登记、取得明确同意后，才出 migration + baseline 并做临时库回放。本稿只是设计文档，不包含这些改动。

## 4. 回滚方式

本稿只有文档，没有运行时行为。实现后的回滚顺序：

1. 前端隐藏入口并回退版本，避免继续调用新路由。
2. `read-service` 回退到实现前镜像。L1 / L0 / `user_article_canvases` 不受影响；旧解析占位继续 404。
3. 新表可先留着不读（不影响阅读）。确认无需保留后再执行：

```sql
DROP TABLE public.user_article_grammar_items;
DROP TABLE public.grammar_parse_cache;
```

如果同一迁移删除了 `sentence_parse_cache`，按实现前的 schema 快照 / baseline 恢复。回滚不能动用户的 L1 和正文。

## 5. 验收标准

| # | 检查项 | 标准 | 怎么验 |
|---|---|---|---|
| 1 | 三层分离 | L0 正文只有一份；可分别隐藏 L1 / L2；关掉一层另一层仍正常 | 前端手测 |
| 2 | L2 不进画布 | 拆分前后 `canvas_version`、`annotations` 不变；L2 不占 2000 条 / 256KB；画布 409 不影响 L2 | 调接口 + 查库对比 |
| 3 | 拆分入参 | 合法整句/整段 → 200；锚点越界、text 与锚点不一致 → 400/10001，且不调 LLM、不写数据 | 契约测试 |
| 4 | 输出校验 | `labels` 仅封闭词表；`0<=start<end<=text.length`；同 span 唯一 tag；无交叉；无 parent / 短语；有 `translation_zh` | 单测校验器 + 样例 |
| 5 | 缓存与版本 | 同 text + parser_version 跨用户只调一次 LLM；版本变化后重新调用，旧 cache 不再命中 | 统计调用次数 + 换版本重放 |
| 6 | 持久化恢复 | 成功拆分后重新打开文章，L2 原样恢复，不发 LLM 请求 | 手测 + 路由计数 |
| 7 | 替换与删除 | 后拆选区替换所有相交旧 item，不相交保留；删除只去该 item；失败不破坏旧数据 | 按序调接口后对比 GET |
| 8 | 失配保护 | 正文改后 anchor / text_hash 对不上，不显示错位标签；不自动调用，提示重拆 | 改测试正文后重放 |
| 9 | 超时/失败 | LLM 超时或返回非法 → 502/90004；没有部分数据入库，UI 保持原状可重试 | 假上游注入 |
| 10 | 操作体验 | 选半句会扩为整句；选多段被拦；拆分中按钮置灰；结果标 AI 生成；翻译可见 | 手测 |
| 11 | 几何不落库 | 缩放、窗口大小或布局变化后，L1 / L2 仍贴回原字符；保存的请求和响应中没有像素坐标 | Playwright 缩放 / 改窗口 + 数据断言 |
