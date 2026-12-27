# AGENTS.md

> 给在本仓库工作的 AI agent 的规则。人类协作者看 [CONTRIBUTING.md](CONTRIBUTING.md)。
> 文件名用 `AGENTS.md`（大写复数）是社区约定，Codex / Claude Code / Cursor 等默认读取这个文件名。

## 0. 开工前先读

**第一件事：确认你在最新版本上。**

```bash
git fetch origin
git status -sb                    # 看 ahead / behind
git log --oneline -1 origin/main  # 远端 main 现在到哪了
```

- 落后就 `git merge --ff-only origin/main`（在别的分支上就先切回 main 再切回去，或 rebase）
- **不要**在不知道落后多少个提交的情况下动文件——基于旧版本改，PR 的 diff 会混进别人的改动
- `git pull` 偶尔会卡在网络上没有输出：拆成 `git fetch` + 本地 `merge --ff-only` 两步，能看出卡在哪
- 动手前还要确认：当前分支**不是** `main`，且基于最新的 `origin/main`
- **先确认仓库边界。** 看当前仓库根、`git remote -v` 与相关同级仓库的 README，确认目标目录属于哪个仓库。前端代码（含 Reader SPA）只在独立仓库 [retain-the-word-frontend](https://github.com/Taler97/retain-the-word-frontend) 的 `reader/`；本仓库只放后端、契约、网关配置和跨服务设计稿。事故教训见 §9。

| 文件 | 管什么 | 什么时候必读 |
|---|---|---|
| [docs/core/00-PRD.md](docs/core/00-PRD.md) | 产品语义、**已确认决策** | 任何业务改动 |
| [docs/core/01-architecture.md](docs/core/01-architecture.md) | 服务边界与红线 | 涉及跨服务 |
| [docs/core/02-api-contract.md](docs/core/02-api-contract.md) | 字段与格式的**唯一权威** | 改接口 |
| [docs/core/03-db-schema.md](docs/core/03-db-schema.md) | 表设计 | 碰数据库 |
| [docs/core/04-dev-handbook.md](docs/core/04-dev-handbook.md) | 分工、联调顺序 | 开工前 |
| [docs/core/05-progress.md](docs/core/05-progress.md) | **当前进度与阻塞项** | 每次开工 |
| [docs/core/06-fsrs.md](docs/core/06-fsrs.md) | FSRS 算法与黄金用例 | 碰调度 |
| [docs/core/07-fsrs-architecture.md](docs/core/07-fsrs-architecture.md) | 训练/compute 分离等架构决策 | 碰 train |
| [db/README.md](db/README.md) | 基线、角色、迁移流程 | 碰数据库 |

**文档打架时以「谁更专门」为准**：业务语义 → PRD；字段格式 → 契约；算法 → 06；架构取舍 → 07。
拿不准就先报告，不要自己选一个当真理（见 §7）。

## 1. 协作流程（硬性）

- **禁止**直接 push `main`。它受保护，技术上也会失败。
- **禁止**自行合并任何 PR——**包括自己提的**。合并是仓库 owner 的决定。
- **禁止** force push 到别人可能正在用的分支。
- 一切改动走：`分支 → PR → review → 人合并`。
- 分支命名 `feat|fix|docs/<scope>-<简述>`；提交信息 `<type>(<scope>): <描述>`，见 [CONTRIBUTING.md](CONTRIBUTING.md)。
- **一个 PR 只做一件事**。
- **栈式 PR**（依赖尚未合并的上一个 PR）：base 必须指向前一个分支，并在 PR 正文开头写明合并顺序。否则 diff 会读成一大坨。

### 1.1 设计稿先行（RFC）

**在设计稿 PR 合并之前，不要写实现。** 代码、migration、seed、部署脚本都算实现。

| 步骤 | 谁做 | 产物 |
|---|---|---|
| 1 | agent | 在 `services/<service>/design/<主题>.md`（跨服务则 `docs/design/`）写设计稿 |
| 2 | agent | 提**只含文档**的 PR |
| 3 | 人 | 审核并合并 |
| 4 | agent | 才写实现，实现 PR 正文首行贴「依据：<设计稿路径>」 |

- 模板：通用设计用 `docs/design/_模板-设计稿.md`；**服务整体重写（换语言/换表/换架构）用 `docs/design/_模板-服务重写设计稿.md`**，必须写旧实现→新实现映射、接口兼容矩阵、行为差异、数据迁移/切换、测试迁移与旧实现清理；重写 SOP 见 [CONTRIBUTING.md](CONTRIBUTING.md)「服务重写 SOP」。
- 重写类设计稿合并后旧实现冻结：只修阻断联调的 bug，不再加新功能；实现 PR 按设计稿切片，完成判定含旧代码/旧表清理与文档同步。
- **不适用**：错别字、坏链接、公式写错、文档自相矛盾——这些直接提 PR。
- **口头同意不算数**：对方说"可以"只代表方向，不代表方案已定。聊完仍然要出设计稿。
- 拿不准是"事实纠错"还是"新决策"时，**按设计稿处理**（问一句比返工便宜）。

## 2. 数据层改动：先商讨，再动手

**"数据层"指**：建表 / 改列 / 改类型、索引、约束、触发器、角色与权限、种子数据、baseline 快照、备份与恢复。

流程，缺一步都不算完成：

1. 先在 [docs/core/05-progress.md](docs/core/05-progress.md) §3 登记要改什么、为什么
2. **取得人明确同意**（聊天里明确说"可以"也算，但要留记录）
3. 写 `db/migrations/YYYYMMDDHHMM__<service>__<desc>.sql`
4. 同一个 PR 里更新对应的 `db/baseline/NN-<db>.sql`
5. 临时库回放验证：建空库 → 跑 baseline → 表数对得上 → 删临时库
6. 动手前先快照（`pg_dump --schema-only`）

**禁止**：

- 用 `psql` 手改库之后不同步文件——这是本项目最想避免的债
- `DROP` / `TRUNCATE` / 无 `WHERE` 的 `UPDATE`，除非明确要求且已确认备份
- 改 `shopp`、`nova` 等其他项目库的属主或权限
- 改别人服务库的表结构：`svc_srs` / `svc_user` / `svc_train` / `svc_stats` 归 A 线，`svc_word` / `svc_read` 归 B 线

## 3. 文档改动也必须提 PR

- `docs/` 下任何文件、根目录 `README.md`、`services/*/README.md` 的修改，**一律走 PR**。
- 契约（`02`）和算法（`06`）是**交汇接口**，改动需双方确认。
- 改文档时同步检查三件事：
  - 相对链接是否可达（移动/改名文件时尤其）
  - 有没有和别的文档矛盾（典型：兜底策略、参数是数据还是常量）
  - 进度看板 §3 是否需要新增或关闭条目

### 3.1 内容写在哪个文件（分层，不可越级）

**服务级的技术细节、实现方案、选型理由，一律写在该服务的 README；公共文档只保留一句指针。**

| 层 | 文件 | 只放什么 | **不放什么** |
|---|---|---|---|
| 流程规范 | `CONTRIBUTING.md`、`AGENTS.md` | 怎么协作、怎么写代码、红线清单 | 任何单个服务的实现细节与选型理由 |
| 项目门面 | 根 `README.md` | 产品定位、服务一览（一行职责）、文档索引 | 技术细节、内部设计 |
| 跨服务事实 | `docs/core/01`~`docs/core/07` | 契约（02）、表设计（03）、跨服务决策（01/07）、算法规范（06）、进度（05） | 单服务内部实现细节 |
| **服务文档** | `services/<svc>/README.md` | **该服务的职责边界、技术选型、内部设计、接口、交付物、已知限制** | 别的服务的事 |

- 判据：这句话如果换掉服务名就说不通，它属于服务文档；如果去掉服务名仍然成立，才考虑放公共文档。
- 跨服务的东西（契约、表、降级策略）本来就在 `docs/`，那是它们的家，不算越级。
- 公共文档里出现服务细节时，优先**删掉并加指针**，不要复制一份——复制必然漂移。

**例外：`docs/core/05-progress.md` 是共享台账**，两人共同维护，允许按服务列出**状态级**信息（进度、技术栈、负责人、阻塞）。

- 它只记**状态**，不记**理由**：选型理由、内部设计、实现方案仍然只属于服务 README。
- 判据：台账里每格应是**一个词或一个状态**（`Python` / `待定` / `✅` / `⬜`）。要写"因为…所以…"，就该去服务 README。
- 两人同时改容易冲突：**只动自己负责的那几行**，不要整表重排。

## 4. 红线（NEVER）

- 不跨库直连、不 JOIN 别人的库；跨服务只走 HTTP
- `srs-service` 不实现 FSRS 公式（compute 不可用时**降级**，不做本地兜底）
- 离线 trainer 不连数据库，只产出 `model.json`
- 对外不暴露 bigint 自增 ID，只用 `string_id`
- 不用字符串传数值/布尔
- 不改已确认决策（[docs/core/00-PRD.md](docs/core/00-PRD.md) §7 那六条）
- 不碰 B 机的 `sshd_config`、`sudoers`、`/root/.ssh/authorized_keys`
- 不在 B 机上跑训练 / 编译 / 大容器（可用内存约 1.3 GB）

## 5. 凭据与隐私

- `.local/` 下任何内容**永不提交**。它已在 `.gitignore` 里，不要绕过。
- **不在对话、日志、PR 正文里输出口令**；要核对就贴掩码形式（`postgresql://svc_word:***@...`）。
- 提交前自查：`git diff --cached` 里不该出现口令、公网 IP、主机名、密钥指纹。
- 训练数据离开 B 机前只导出白名单字段（见 `02-api-contract.md` §4.1），不含用户画像。

## 6. 验证义务

- 说"改好了"必须能指出**现场证据**：命令输出、PR diff 链接、回放结果。
- 文档改动 → 跑一遍相对链接检查
- SQL 改动 → 临时库回放
- 代码改动 → 单测 + 契约测试（`06` 的黄金用例）
- 推送后对**已推送到 GitHub 的真实内容**再扫一次敏感信息，不要只扫本地暂存区
- **批量写操作不要吞输出**：每一条之后都读回验证（`gh issue edit` 之后 `gh issue view` 确认内容真的写进去了），任何一条失败就停下，不要继续往下批量

## 7. 决策纪律

- 已有决策（PRD §7）是结论，不是"参考意见"。
- **发现文档之间打架：先报告，再改**。不要自己挑一个悄悄改掉另一边。
- 新想法先记进 `docs/core/05-progress.md`，等人点头再落地。
- 不确定就问。**猜错的成本远高于多问一句。**

## 8. 本机与环境

- **技术栈按服务定，不要求全栈统一。** 只有 `train-service`（compute）与离线 `trainer` 必须用 Python
  ——它们共享同一份 FSRS 公式（见 `docs/core/07-fsrs-architecture.md`）。各服务选型见该服务 README（§3.1）与 `docs/core/05-progress.md` §4.1。
- **不要假设所有服务同栈。** 跨服务只走 HTTP，语言不一致不是问题，但字段格式必须严格按
  `docs/core/02-api-contract.md`——多栈之下，契约文档的地位比单一栈时更高。
- 某个服务用什么语言/框架，只看该服务的 `README.md`；没写就问，不要自己挑。
- 未经确认不引入新的框架、依赖或服务。
- 修改本机**全局配置**（`git config --global`、`~/.ssh/config`、系统服务）前必须告知并说明原因。
- 操作服务器优先只读；任何写操作前先说明意图。

## 9. 仓库边界：2026-12-23 的失败教训

**事实**：Reader SPA 是独立仓库 [retain-the-word-frontend](https://github.com/Taler97/retain-the-word-frontend) 的 `reader/`，不属于本后端仓库。2026-12-23 做点词查词时，我误以为它在本仓库 `apps/reader`，在错位置改了代码，合并 PR #105 并部署到 `/opt/reader`，还开了进度 PR #106；用户指出两个仓库和目录彼此独立后才发现。

**为什么会发生**：

- 没有在动手前核对当前仓库根、`git remote -v`、相邻仓库与 README；本地恰好有个 `apps/reader`，就把它当成 monorepo 的一部分。
- 旧设计稿写着的 `apps/reader` 被当成现状与授权，没有发现它与实际仓库边界矛盾。文档、目录、用户说法冲突时应该停下问。
- 本地能安装、构建、测试通过，被当成了「仓库归属正确」的证据；部署前也没有再核对构建产物的来源仓库与 commit。
- 责任在这次执行者，不该推给旧文档；看到异常就应核实。

**以后必须**：

1. 任务开始先确认仓库边界：看 repo root、`git remote -v`、同级目录与相关 README。涉及前端只改 `retain-the-word-frontend`；本仓库没有 `apps/reader`，也不新建前端源码目录。
2. 文档与实际情况冲突时先报告 owner，不擅自选一边，更不能凭旧稿继续实现或部署。
3. PR 正文写清仓库与关键路径；上线前核对「哪个仓库的哪个 commit → 构建 → 哪个部署目录」。
4. 不以「本地 build 成功」证明仓库归属；跨仓引用写绝对链接并在那个仓库完成验证。
