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

## 设计稿先行（RFC）

改动分两类，流程不同：

| 类型 | 例子 | 流程 |
|---|---|---|
| **设计稿** | 新功能、新表或改列、新接口、新数据源、架构调整 | 先提**纯文档** PR → 对方 approve 并合并 → 再提实现 PR |
| 事实纠错 | 错别字、坏链接、公式写错、文档自相矛盾 | 直接提 PR |

### 设计稿放哪

| 范围 | 位置 |
|---|---|
| 单个服务 | `services/<service>/design/<主题>.md` |
| 跨服务（涉及 2 个以上服务，或表 / 契约 / 数据口径） | `docs/design/` 下按现有编号续 |

模板见：

- 通用功能/接口/架构设计：[docs/design/_模板-设计稿.md](docs/design/_模板-设计稿.md)
- 服务整体重写（换语言 / 换表结构 / 换架构）：[docs/design/_模板-服务重写设计稿.md](docs/design/_模板-服务重写设计稿.md)

### 设计稿必须写清五件事

1. **要解决什么问题**：现状 + 痛点，最好带实测数据
2. **方案**：主方案 + 备选，以及为什么选它
3. **影响面**：哪些表 / 接口 / 服务 / 已存数据会被动到
4. **回滚方式**：数据改动尤其要给可执行的 SQL
5. **验收标准**：怎么算做完了

### 为什么

两个人并行开发，口头结论会散、会记错、会各理解一半。设计稿是唯一能被 review 的东西。
而且**纯稿合并之后实现才有依据**——否则代码 review 时没有参照物，只能凭印象。

> 口头同意只代表"方向可以谈"，不代表方案已定。聊过之后仍然要出设计稿。

### 服务重写 SOP

现在的表结构改造（如 v2）和技术栈定稿会让多个服务需要重写；重写比新增功能影响面大，按下面的顺序走：

1. **先对齐跨服务基线**：更新/确认 `docs/core/01`、`docs/core/02`、`docs/core/03`、`docs/historyDesign/14`、`docs/historyDesign/15` 与 [技术栈选定.md](docs/historyDesign/技术栈选定.md)，再开始单个服务的设计。不要把“目标契约还没定”带进实现。
2. **每个服务一份重写设计稿**：放 `services/<service>/design/`，用 [重写模板](docs/design/_模板-服务重写设计稿.md)，纯文档 PR。必须写清：旧实现盘点、旧→新映射、接口兼容矩阵、行为等价与有意差异、数据读写矩阵、迁移/切换/回滚、测试迁移、文档同步清单、待确认项。
3. **依赖顺序推进**：按服务依赖排，例如 `auth-service → user-service → word-service → train-service → srs-service → read-service → stats-service`；不要等所有服务一起开工。
4. **旧实现冻结**：重写设计稿合并后，旧 Python/TS 过渡代码只修阻断当前联调的 bug，不再加新功能；新行为只在新栈实现。
5. **数据层单独过闸**：建库/改表/角色/基线/种子先按 [AGENTS.md](AGENTS.md) §2 登记并取得明确同意，再提 migration + baseline + 临时库回放 + 快照。
6. **实现 PR 切片**：一个 PR 只做一件事，正文首行写 `依据：services/<service>/design/<主题>.md`；按“骨架/配置/store → 核心用例 → HTTP 接口 → 运维脚本”拆分；每个切片带单测，涉及 SQL 带真库用例，涉及交汇接口带契约测试。
7. **重写完成判定**：行为等价清单逐条核过、有意差异已记录；接口契约与 `docs/core/02` 一致；数据迁移行数/id/唯一键校验一致；旧代码/旧表按计划清理；`docs/core/05` 状态与证据、服务 README 目录索引、`docs/core/09`（如影响前端）同步更新。

> 重写不是“把旧代码翻译成新语言”。旧测试是行为清单，必须迁成新测试；无法等价的行为要在设计稿里明说，而不是悄悄改变。

## 联调约定

1. 交汇接口先 mock 后替换：被调方先用假数据返回，调方不阻塞
2. 接口变更必须同步更新 [docs/core/02-api-contract.md](docs/core/02-api-contract.md)
3. 联调顺序见 [docs/core/04-dev-handbook.md](docs/core/04-dev-handbook.md) 第 2 节

## 代码规范

- 各服务独立配置，服务间地址走环境变量
- 禁止服务间直连对方数据库
- 禁止对外暴露 bigint 自增 ID（用 string_id）
- 禁止用字符串传数值 / 布尔
- DDL 变更走 migration，禁止手改库
- **服务级的技术细节（选型、内部设计、实现方案）写在该服务的 `services/<service>/README.md`**，
  公共文档（本文件、根 `README.md`、`AGENTS.md`）只放流程与指针，不复制服务细节
