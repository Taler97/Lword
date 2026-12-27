# read-service 语法解析 Qwen 适配设计稿

> 状态：已合并（PR #99），并已实现、部署与真实千问验收（PR #100；见[进度 §1.29](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#129-阅读语法-parse-qwen38-flash-上线与真实千问验收2026-12-21已部署)）。本文保留设计时点内容。
>
> 依据：[02 API 契约](../../../../core/02-api-contract.md)、[22 阅读画布与语法拆分实施设计稿](../../../22-阅读画布与语法拆分实施设计稿.md)、2026-12-21 B 机对真实千问接口的探测。代码基线：`origin/main` `121446c`。

| 项 | 值 |
|---|---|
| 主题 | read-service 语法解析由 DeepSeek Chat 切到千问 Qwen3.8-Flash：词边界提示 + 关闭 thinking + 最多一次输出纠错 |
| 作者 | lead |
| 日期 | 2026-12-21 |
| 范围 | 单服务 `read-service` 的 LLM 适配器、版本常量、GrammarService、测试和文档；不改 API 形状、前端和数据库 |
| 状态 | 已合并（PR #99），并已实现、部署与真实验收（PR #100；见进度 §1.29） |
| 数据层 | 无；不改表、列、索引、约束、角色或种子数据 |

## 1. 要解决什么问题

### 1.1 当前阻塞

用户提供的 key 是阿里云千问 AI 平台 key，不是 DeepSeek key。2026-12-21 用该 key：
- 请求 DeepSeek 的 `/models`、`/user/balance` 均返回 `401 Authentication Fails`；
- 请求千问 Chat Completions 的 `deepseek-chat` 返回 `404 model_not_found`。

而 `grammar-v1` 把模型写死为 `deepseek-chat`：`services/read-service/src/domain/grammar-version.ts:5-10`，`GRAMMAR_LLM_BASE_URL` 的默认值也是 DeepSeek（`services/read-service/src/config.ts:18-21`）。只改环境变量或只换 base URL 都不够：模型 ID、请求格式和输出稳定性必须一起验证。当前线上真实 `POST /read/.../grammar/parse` 因此仍是 `502 / 90004`，不能算真实语法解析验收通过。

已关闭的前稿 [#98](https://github.com/Taler97/retain-the-word/pull/98) 曾在百炼 `dashscope` 上选 `qwen-plus` 并保留 v1 prompt；本稿以 2026-12-21 对实际 key 的探测重新选型，模型、提示词和纠错策略与它不同，两稿差异提请评审确认。

### 1.2 实测证据

以下都是 B 机对真实千问接口的探针（2026-12-21），输入取自公版文章正文；**小样本，不是生产 SLO**：

| 配置 | 结果 | 判断 |
|---|---|---|
| qwen3.8-flash，默认 thinking，原 v1 prompt | 198 字符通过，62.96s | 超过 20s LLM 超时和 25s 路由上限 |
| qwen3.8-flash，`enable_thinking:false`，原 v1 prompt | 198 字符输出切词，校验失败 | 只关 thinking 不够 |
| qwen3.8-flash，关闭 thinking + 词边界提示 | 67 字符 3/3（1.49–1.95s）；198 字符 4/4（5.17–6.06s） | 快且稳定 |
| 上一行 + 8 句正文样本（81–187 字符） | 首次 7/8；一次纠错后 8/8（7 句首次通过，1 句第 2 次通过）；8 句合计 26.74s | 选此方案；超时预算不变 |

另外看过的候选：qwen3.7-plus 默认 55.7s，`thinking_budget` 实测不生效（46–65s）；qwen3.7-flash 边界校验失败；qwen-plus 失败于同一 span 两个标签，打开 thinking 后 >120s；qwen3.6-plus 103.9s；qwen3.7-max / qwen3.8-max / qwen4-max 关闭 thinking 仍失败。qwen3.8-flash 的 `thinking_budget` 1024/2048 在短句能过、长句仍失败，`reasoning_effort:low` 也需 19–34s，均不满足现有 20s 预算。

8 句探针的首次失败都是模型用了词表外的「直接宾语」「间接宾语」；加一句标签提醒后仍会偶发。更早的 198 字符探针则出现过边界切词。因此方案同时包含标签清单、词边界提示和一次“把校验错误反馈给模型”的纠错，而不是只换模型或盲重试。

## 2. 方案

### 2.1 模型、接入地址与版本

本稿建议直接改模型并升版本，**模型 ID 仍不走环境变量**：

| 常量 | v1（现状） | v2（本稿） |
|---|---|---|
| `parserVersion` | `grammar-v1` | `grammar-v2` |
| `promptVersion` | `prompt-v1` | `prompt-v2` |
| `schemaVersion` | `schema-v1` | `schema-v1` |
| `modelId` | `deepseek-chat` | `qwen3.8-flash` |

- 供应商为阿里云千问 AI 平台北京兼容接口；OpenAI 兼容基址 `https://cn-beijing.maas.qianwenaiapi.com/compatible-mode/v1`（[平台北京接入信息](https://platform.qianwenai.com/docs/developer-guides/getting-started/beijing-access-information)）。探针也验证了同区域域名 `cn-beijing.maas.qwencloudapi.com` 可用；本稿采用前者并在部署时由 `GRAMMAR_LLM_BASE_URL` 显式配置。
- `GRAMMAR_LLM_BASE_URL` 的代码默认值同步改为该千问地址；`GRAMMAR_LLM_API_KEY` 仍只来自受保护 env。默认值变更写进 env 示例和 README。
- 一次 cache miss 最多两次模型调用（见 §2.3），共享现有 **20s** `GRAMMAR_LLM_TIMEOUT_MS` 总预算；路由局部 25s 上限和网关 30s 不变，不新增配置项。
- 词表、`validateGeneratedResult` 规则和 `schemaVersion` 都不改。旧 `grammar-v1` 共享缓存不命中；旧 L2 仍留在库里并按 stale 计数。

### 2.2 请求：词边界提示

在 `domain/grammar.ts` 抽出（校验器也复用）英文词元扫描：`/[A-Za-z]+(?:['’][A-Za-z]+)*/g`。取每个词元的 `start/end`（UTF-16 偏移、去重、升序），作为本次 text 的边界候选；这些边界正是校验器禁区之外的位置，不在 prompt 侧再发明一套切词规则。

请求仍只有静态 system prompt 和本次 text 的派生内容，不带全文、其他文章、用户信息或历史。system prompt 在原 14 个封闭 tag 和边界规则后追加：

```text
为避免下标错误，用户消息会附带原文和词元的 UTF-16 下标表。
所有 label 的 start 和 end 只能从给出的边界整数中选取；不要自己重新数下标。
tag 也只能使用系统消息中列出的 14 个标签：主语、谓语、宾语、定语、状语、补语、表语、系动词、主语从句、宾语从句、表语从句、同位语从句、定语从句、状语从句。
不得使用「直接宾语」「间接宾语」等表外名称。
```

user content 为：

```text
原文（长度 {text.length}）：
{text}

词元下标（start-end 词）：
{start}-{end} {token}
...

可用边界整数：{升序、逗号分隔的边界}
只返回规定的 JSON 对象。
```

探针里同一条原文只进一次 user message；第二次纠错追加在对话尾部（见 §2.3）。边界提示由 `text` 确定性生成，不能来自正文外的数据。实现需保持 `matchAll` 的 UTF-16 下标语义，并覆盖弯引号、缩写和标点样本。

### 2.3 最多一次纠错重试

- 缓存未命中时，首次调用带上 §2.2 的 system + user 两条消息。
- **只在上游 2xx 有非空 `message.content`、但该 content 不是严格 JSON 或未通过 `validateGeneratedResult` 时**，允许第二次调用：追加 `{ role: 'assistant', content: 上次原文 }`，再追加一条 user 纠错消息，给出上次校验错误（或 “不是合法 JSON”）、14 个合法 tag 以及“start/end 只能用边界整数”；要求只输出完整 JSON，不解释。探针使用的措辞是：`上一个回答未通过校验：<error>。请只修正违规的标签或区间并重新输出完整 JSON；tag 只能是 …；start/end 只能使用边界整数。不要输出解释。`
- 最多 2 次调用，第二次仍是同一份 text、同一份 boundary hints；两次调用共用同一个 20s deadline/AbortSignal，不能给重试再重置 20s。HTTP 非 2xx、缺 key、网络错误、超时、请求中止、无 content 都不重试。第二次仍不合法 → `502 / 90004`，不写共享缓存也不写 L2；两次的总耗时、尝试次数和错误名只记日志，不记原文或 key。
- `GrammarGenerator` 的内部端口改为接收 `GrammarMessage[]`、返回 `message.content` 原始字符串（`JSON.parse` 与 `validateGeneratedResult` 都留在 service）。这样第二次可原样带回 assistant 上次输出，并且能区分“可纠正的输出失败”与传输失败；该接口不对外暴露。`HttpGrammarGenerator` 只负责 POST `/chat/completions` 和解析响应，Qwen 专属参数在这里加：`enable_thinking: false`、`temperature: 0`、`response_format: {type:"json_object"}`；只取 `choices[0].message.content`，不记/不存 reasoning 字段。
- 成功的一个 parse 在共享缓存只保存最终通过校验的结果，沿用原 `(text_hash, grammar-v2)` 缓存键和 L2 替换逻辑；缓存命中仍不调模型。

### 2.4 实现落点

| 文件 | 变更 |
|---|---|
| `services/read-service/src/domain/grammar-version.ts` | 常量改 `grammar-v2 / prompt-v2 / schema-v1 / qwen3.8-flash`；system prompt 追加边界说明；导出构造首次/纠错消息的纯函数 |
| `services/read-service/src/domain/grammar.ts` | 抽词元/合法边界 helper，校验器复用；不改变校验标准 |
| `services/read-service/src/clients/grammar.ts` | 适配 messages 接口；加 `enable_thinking:false`；返回 content 原文；不新增依赖、不引入 SDK |
| `services/read-service/src/service/grammar.ts` | 解析 JSON、校验、最多一次纠错、共享 timeout signal；日志加尝试次数，不记原文 |
| `services/read-service/src/config.ts`、`services/read-service/deploy/read-service.env.example` | 默认 base URL 改千问；注释/示例更新；无新 env |
| `services/read-service/test/{unit,contract,integration}/grammar*.test.ts` | 更新硬编码的 grammar-v1 / model 断言，并新增边界提示、重试边界、共享超时测试 |

## 3. 影响面

| 维度 | 影响 |
|---|---|
| 表 / 列 | **不动**。`grammar_parse_cache`、`user_article_grammar_items` 结构、索引和权限都不变；不需要 migration/baseline/seed |
| 接口 | 形状、状态码和错误码不变；`parser_version` 值从 `grammar-v1` 升为 `grammar-v2`；文档中“固定 deepseek-chat、不自动重试”的描述需在实现 PR 改为 qwen3.8-flash、最多 2 次 |
| 服务 | 只改 read-service；auth/user/srs/word/stats/train 不读不改 |
| 前端 | 无代码变更；`parser_version` 在响应中只作为不透明版本字段返回，前端不解析、不硬编码；旧 L2 继续通过现有 stale 计数提示重建 |
| 已存数据 | 不迁移。v1 cache 不命中；v1 L2 仍保留但按 stale 计；v2 成功结果照现有规则覆盖相交旧项 |
| 文档 | 实现 PR 同步 `docs/02` §6.8、`docs/03` `parser_version` 说明、`docs/22` §2.6、`services/read-service/README.md`、`docs/core/05-progress.md`。本设计 PR 只新增本稿和进度台账 |
| 运维 | 部署时设置 `GRAMMAR_LLM_BASE_URL` 为千问兼容地址并保留已有 key；不新增系统依赖、服务或容量组件；部署需人批准 |

**明确不做**：不改 14 个语法 tag、不改结果 schema/校验规则、不改前端、不新增数据库字段、不做流式、不做跨供应商自动 fallback、不做定时预热/批量、不添加 SDK 依赖、不把模型或 thinking 开关暴露为环境变量。

### 3.1 备选与取舍

| 方案 | 实测 / 代价 | 结论 |
|---|---|---|
| 继续 DeepSeek | 现有千问 key 对 DeepSeek 401；需要另拿 DeepSeek key | 不走本设计 |
| 保留 Qwen 默认 thinking，只加大超时 | qwen3.8-flash 62.96s；qwen3.7-plus 55.7s；会打破 20s LLM / 25s 路由 / 30s 网关预算 | 拒绝 |
| 关 thinking、不加边界提示 | 198 字符切词校验失败；靠模型自己数 UTF-16 下标不稳 | 拒绝 |
| 调 thinking_budget / reasoning_effort | 1024/2048 长句仍失败；effort:low 19–34s | 拒绝 |
| 换其它 Qwen 型号 | qwen3.7-plus 等默认 55s+，max/flash 变体边界失败；无全面更优证据 | 不选 |
| **qwen3.8-flash + 边界提示 + 关 thinking + 一次纠错** | 见 §1.2；8 句全部最终通过但有一句需二次调用 | **推荐** |

## 4. 回滚方式

本设计**没有数据层改动**，不需要执行 SQL，也不修改旧 cache/L2 的结构。

- 代码/配置回退：回退实现 PR（回到 `121446c` 的 `read-service` 构建），恢复之前的 `GRAMMAR_LLM_BASE_URL` 值，重启 read-service。回退后语法解析恢复现状（旧 `grammar-v1` + DeepSeek 配置在现有 key 下仍为 `502 / 90004`），其它读接口不受影响。
- 过程中写入的 `grammar-v2` cache 行和 L2 行继续留在库里；旧代码的 GET 不返回它们，只把 L2 计入 `stale_item_count`。不要删表或回滚 schema。已经被 v2 parse 覆盖掉的 v1 L2 不会自动恢复，用户可重新解析。
- 前一次已合并的 PR #96 修复（`reply.raw` 正常关闭不误 abort）不随本设计回滚；它仍保留在基线中。

## 5. 验收标准

| # | 检查项 | 标准 | 怎么验 |
|---|---|---|---|
| 1 | 版本与模型 | `GRAMMAR_PARSER` 导出 `grammar-v2 / prompt-v2 / schema-v1 / qwen3.8-flash`；任意一项变化都要求换 parserVersion | 单测断言常量；缓存键按 `grammar-v2` 构造 |
| 2 | 请求格式 | POST `/chat/completions`，`model:"qwen3.8-flash"`、`temperature:0`、`response_format:{type:"json_object"}`、`enable_thinking:false`；只有 system + 派生 user 消息，无全文/用户数据 | 单测检查 fetch body；mock server 记录请求次数与 body |
| 3 | 边界提示 | 词元 start/end 与校验器同一套扫描（UTF-16），边界升序去重；不切窄半词；原 text 原样包含 | 单测覆盖 67/198 字符、弯引号、缩写、标点，断言边界合法且 system 含 14 tag 与禁止表外 tag |
| 4 | 首次成功不重试 | mock 首次返回合法 JSON → 只 1 次模型调用，写 cache/L2，返回 200 | service 单测 + 现有集成链路 |
| 5 | 最多一次纠错 | mock 首次返回非法 JSON 或 `GrammarValidationError`，第二次合法 → 恰好 2 次调用，请求带 assistant 上次 content + 纠错 user 消息；最终 200 并只缓存最终结果 | service/集成单测，断言 messages 数组和调用计数 |
| 6 | 失败边界 | 两次均非法 → `502 / 90004`，cache 与 L2 均不写；非 2xx、缺 key、超时、abort、无 content 不触发第二次调用；总耗时不超过共享 20s deadline | mock 慢响应/错误响应/断开用例；查日志只有错误名/耗时/attempt_count，不含正文/key |
| 7 | 回归 | `npm run typecheck`、`npm test` 通过；设 `READ_TEST_DATABASE_URL` 时既有集成测试全过；旧的 14 tag、200 labels、交叉/重叠校验不变 | 本地 read-service 测试；设置临时库变量跑全套 |
| 8 | 真实验收（实现合并并获准部署后） | B 机以千问 base + 现有 key 部署；临时用户 parse 原验收句与 8 句样本（81–187 字符）能返回 200 且 parser_version=grammar-v2；第二次取同一 text 命中缓存（日志无第二次模型调用）；写入后按用户清理测试数据，cache 的 grammar-v2 行保留 | 真实 HTTP + 只读查 `svc_read`；完成后清理临时账号/用户行，不打印 key/正文 |

样本 8/8 只用于选型和回归；它不是长期质量承诺。后续如需扩大评价集或改模型，仍需按本稿的同一流程重跑版本/提示/超时验收。
