# 语法拆分 LLM 切换千问设计稿

## 0. 元信息

| 项 | 值 |
|---|---|
| 主题 | 语法拆分（L2）LLM 从 DeepSeek 切换为阿里云百炼千问 |
| 作者 | lead |
| 日期 | 2026-12-20 |
| 范围 | 单服务 `read-service`；前端 `apps/reader` 不改 |
| 状态 | 待评审 |

## 1. 要解决什么问题

- 现有 L2 语法拆分（`POST /read/articles/{article_uid}/grammar/parse`）固定调用 `deepseek-chat`，
  模型 ID 写在 [`src/domain/grammar-version.ts`](../src/domain/grammar-version.ts) 的 `GRAMMAR_PARSER` 里，
  不能通过环境变量切换（[docs/21](../../../docs/21-阅读画布与LLM语法拆分设计稿.md) §2.2：
  `parser_version` 绑定词表、输出结构、prompt 与模型）。
- 线上尚未配置 `GRAMMAR_LLM_API_KEY`，parse 接口按预期降级为 `502 / 90004`
  （[docs/23](../../../docs/23-后端上线变更审批单-74-76.md) §6）。
- owner 已有阿里云百炼 API key，希望改用千问（OpenAI 兼容 Chat Completions 接口）完成同一任务，
  不再使用 DeepSeek 上游。

## 2. 方案

### 2.1 主方案

1. **上游与模型**
   - `GRAMMAR_LLM_BASE_URL` 默认值改为 `https://dashscope.aliyuncs.com/compatible-mode/v1`
     （阿里云百炼 OpenAI 兼容 Chat Completions 地址；代码会在末尾拼 `/chat/completions`）。
     生产如使用业务空间专属域名（`https://{WorkspaceId}.cn-beijing.maas.aliyuncs.com/compatible-mode/v1`）
     由 env 覆盖；key 必须与地域匹配。
   - 模型 ID 仍为代码常量，不走环境变量：`GRAMMAR_PARSER.modelId` 改为 `qwen-plus`
     （以百炼控制台当前模型列表为准；评审如指定带日期快照名或 `qwen-turbo` / `qwen-max`，实现时按评审结论）。
   - 不变：`response_format: {"type": "json_object"}`、固定 system prompt、输出 JSON schema 校验、
     单次调用不自动重试、上游超时默认 20s、路由 `handlerTimeout: 25000`。
2. **`parser_version` 升级**
   - `GRAMMAR_PARSER.parserVersion` 从 `grammar-v1` 升到 `grammar-v2`（模型变化必须换版本）。
   - `grammar_parse_cache` 仍以 `(text_hash, parser_version)` 为键：`grammar-v2` 不会命中旧的
     `grammar-v1` 缓存；旧缓存和旧用户 L2 保留，不删除。
   - 旧 L2 项因 `parser_version` 不匹配按 `stale_item_count` 处理，前端提示重新拆分；
     重新拆分后写新版本项并替换相交旧项。
3. **请求体兼容千问**
   - 在 `src/clients/grammar.ts` 的 Chat Completions 请求体增加 `enable_thinking: false`。
     千问混合思考模型在思考模式下不支持结构化 JSON 输出；本场景只做句子语法分析，不需要思考模式，
     关闭后也能减少输出 token 和延迟（见阿里云百炼[结构化输出文档](https://help.aliyun.com/zh/model-studio/qwen-structured-output)）。
   - 我们的 system prompt 已包含 `JSON` 关键词，满足 `response_format: {"type": "json_object"}` 的提示词要求。
   - `temperature: 0` 保持不变；若百炼实际拒绝该取值，实现验收时再改为 `0.1` 并在实现 PR 说明。
4. **配置与密钥**
   - 新增 env：`GRAMMAR_LLM_API_KEY`（阿里云百炼 key），只写入 B 机
     `/etc/read-service/read-service.env`（`root:root 0600`），不进仓库、不进日志、不输出到对话。
   - `GRAMMAR_LLM_BASE_URL` / `GRAMMAR_LLM_API_KEY` / `GRAMMAR_LLM_TIMEOUT_MS` 三项已在
     `deploy/read-service.env.example` 列出，本次按千问更新示例与默认值。
   - 缺 key 时仍按设计降级为 `502 / 90004`，其余阅读接口不受影响。

### 2.2 不做

- 不让模型 ID 走环境变量（避免运行中换模型但 `parser_version` 未变，导致缓存/用户 L2 语义错乱）。
- 不改 prompt、标签词表、输出 schema、画布（L1）行为、前端交互。
- 不删除旧的 `grammar-v1` 缓存或用户 L2，不写迁移。
- 不改 B-21 网关体积限制、不新增服务、不引 SDK 或依赖。
- 不涉及 `docs/20-画布阅读器Agent设计稿.md` 中的独立 `read-agent-service`（那是另一个未实现的服务）。

## 3. 影响面

| 维度 | 影响 |
|---|---|
| 表 / 列 | 无 DDL。旧 `grammar_parse_cache` 行保留但不再命中；旧 `user_article_grammar_items` 保留并按 stale 处理 |
| 接口 | 无破坏性变更；成功响应里的 `parser_version` 从 `grammar-v1` 变为 `grammar-v2` |
| 服务 | 只改 `read-service` 代码与 B 机配置；`auth` / `word` / `srs` 等不改 |
| 已存数据 | 无需迁移；用户重新拆分旧选区后生成 `grammar-v2` 项 |
| 文档 | `docs/02-api-contract.md`、`docs/03-db-schema.md`、`docs/05-progress.md`、`services/read-service/README.md`、`services/read-service/deploy/read-service.env.example` |
| 配置 | `GRAMMAR_LLM_BASE_URL` 改默认百炼地址；B 机配置 `GRAMMAR_LLM_API_KEY` 并重启 read-service |

## 4. 回滚方式

1. 代码回退到切换前提交，重新构建并部署 `read-service` 的 `dist/`。
2. B 机 `/etc/read-service/read-service.env` 恢复备份：`GRAMMAR_LLM_BASE_URL=https://api.deepseek.com`
   （或删除该行回到旧默认），移除 `GRAMMAR_LLM_API_KEY` 或换回 DeepSeek key，重启 `read-service`。
3. 无需 SQL 数据修复：`grammar-v1` 缓存与用户 L2 一直保留，回退后旧缓存可重新命中；
   `grammar-v2` 新写入的行留在库中，不与 `grammar-v1` 混用。

## 5. 验收标准

| 检查项 | 标准 | 怎么验 |
|---|---|---|
| 自动测试 | `npm test`、`npm run typecheck`、`npm run build` 全过 | `services/read-service` 下执行 |
| 请求体 | LLM 客户端单测断言 `model: qwen-plus`、`enable_thinking: false`、`response_format: {type: "json_object"}` | `test/unit/grammar-client.test.ts` |
| 版本与缓存 | 契约测试断言响应 `parser_version: "grammar-v2"`、缓存键以 `grammar-v2` 开头 | `test/contract/grammar.test.ts` |
| 真实调用 | 用真实用户 token 调 `POST /read/articles/{uid}/grammar/parse`（整句/整段）返回 200，`data.items` 含非空 `translation_zh` 与合法 `labels` | 上线后经网关/阅读器「拆分语法」验证 |
| 缓存命中 | 同 text 重放不再次调用模型 | 日志/计数核对 |
| 旧数据 | 旧 `grammar-v1` 项计入 `stale_item_count`，不显示错位标签；重新拆分后为 `grammar-v2` | 打开旧文章或调 GET grammar |
| 降级 | 缺 key 时 `POST .../grammar/parse` 返回 `502 / 90004`，其余阅读接口正常 | 临时移除 key 或单测覆盖已有路径 |
