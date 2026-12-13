# 协作规范

## 分支策略

- `main`：受保护，只接受 PR，禁止直接 push
- 功能分支：`feat/<service>-<简短描述>`，如 `feat/srs-layered-draw`、`feat/word-normalize`
- 修复分支：`fix/<service>-<desc>`
- 分支从 `main` 切，完成后 PR 回 `main`

## 提交信息

格式：`<type>(<service>): <描述>`

```
feat(srs): 分层随机抽词 5:3:2 + 跨天去重
fix(word): 词元归一漏处理不规则动词
docs: 更新接口契约 fsrs compute 入参
```

type 可选：`feat` / `fix` / `docs` / `refactor` / `test` / `chore`。

## PR 与 Review

- 2 人团队，PR 至少 1 人 review（互相 review）
- PR 描述必须写清楚：改了什么、关联哪个功能 ID、是否需要联调
- 如是对各服务的功能性开发或能力拓展，请在各服务的目录下的README里增加索引（在该服务下的某个目录或某个文件的职责是什么）和说明，包括但不限于（数据流图，调用链图，实现策略）
- 交汇接口（srs↔word、read↔srs、train↔srs）的改动必须双方确认

## 联调约定

1. 交汇接口先 mock 后替换：被调方先用假数据返回，调方不阻塞
2. 接口变更必须同步更新 [docs/02-api-contract.md](docs/02-api-contract.md)
3. 联调顺序见 [docs/04-dev-handbook.md](docs/04-dev-handbook.md) 第 2 节

## 代码规范

- 各服务独立配置，服务间地址走环境变量
- 禁止服务间直连对方数据库
- 禁止对外暴露 bigint 自增 ID（用 string_id）
- 禁止用字符串传数值 / 布尔
- DDL 变更走 migration，禁止手改库
- **服务级的技术细节（选型、内部设计、实现方案）写在该服务的 `services/<service>/README.md`**，
  公共文档（本文件、根 `README.md`、`AGENTS.md`）只放流程与指针，不复制服务细节
