# 32 · 对外品牌改名：Retain the Word → Lword

> 状态：**设计 PR #119 已合并（2026-12-24）；尚未实施。** owner 在 2026-12-24 决定项目对外改名为 Lword；并明确边界：「前端不用清，我们另一个团队正在做下一版前端，GitHub仓库我来改」。GitHub 仓库现已改名为 Lword。
> 本 PR 只改文档，不含实现、数据或部署。

## 0. 元信息

| 项 | 值 |
|---|---|
| 主题 | 后端仓库的对外品牌名从 Retain the Word 改为 Lword |
| 作者 | lead |
| 日期 | 2026-12-24 |
| 范围 | 跨服务：本后端仓库的产品／工程文档、邮件文案、服务描述；不涉及前端仓库与 GitHub 仓库名 |
| 状态 | 设计 PR #119 已合并（2026-12-24）；尚未实施 |
| 依据 | owner 2026-12-24：「整个项目对外改」；「前端不用清，我们另一个团队正在做下一版前端，GitHub仓库我来改」 |

## 1. 要解决什么问题

- 域名已经是 `lword.online`，但验证码邮件的发件人仍是 `Retain the Word <no-reply@lword.online>`，主题和正文也都写着 `Retain the Word`；根 README 与工程文档的项目名也还是旧名。对外存在两套名字。
- owner 已确定新的对外品牌名为 **`Lword`**（按这个大小写），需要把用户和外部读者能看到的品牌字样统一。
- 2026-12-24 在 `main` `d30f2d6` 上只读盘点 `git grep -I -i -E 'retain[ _-]+the[ _-]+word'`：命中 240 行。绝大多数是 `retain-the-word` 仓库 slug／Go module path／链接／`aud`，不能按展示文案替换；按展示文字逐项筛出的目标见 §2.2（其中 `README.md:11` 的演示 alt 文案来自新合入的 PR #118）。
- 因此不是全局查找替换：对外展示的字样要改；技术标识、链接 slug 与已发生的历史证据不改。

## 2. 方案

### 2.1 统一写法

品牌名固定写作 `Lword`：`L` 大写、`word` 小写；不写成 `LWord`、`LWORD` 或中文名。需要空格时写成 `Lword 注册验证码`。

### 2.2 要改的对外文案

| 位置 | 现值 | 改为 |
|---|---|---|
| `README.md:1` | `# Retain the Word` | `# Lword` |
| `README.md:11` | 演示封面的 `alt="Retain the Word 产品演示：读到的，留下来的。点击观看完整视频"` | alt 改为 `Lword 产品演示：读到的，留下来的。点击观看完整视频`；媒体链接与文件名不动 |
| `docs/README.md:1` | `# Retain the Word · 工程 README` | `# Lword · 工程 README` |
| `deploy/gateway/README.md:1` | `# Retain the Word 开发期对外网关` | `# Lword 开发期对外网关` |
| `deploy/gateway/nginx.conf:1` 注释 | `# Retain the Word 开发期对外网关（Nginx，监听 80）` | `# Lword 开发期对外网关（Nginx，监听 80）` |
| `deploy/gateway/retain-gateway.service:2` | `Description=Retain the Word API Gateway (Nginx on port 80)` | `Description=Lword API Gateway (Nginx on port 80)` |
| 7 个 `services/*-service/deploy/*-service.service:2` | `Description=Retain the Word <服务名>` | `Description=Lword <服务名>` |
| `services/trainer/pyproject.toml:8` | `Offline FSRS-6 trainer for Retain the Word` | `Offline FSRS-6 trainer for Lword` |
| `services/auth-service/deploy/auth-service.env.example:22` | `AUTH_EMAIL_FROM=Retain the Word <no-reply@lword.online>` | `AUTH_EMAIL_FROM=Lword <no-reply@lword.online>` |
| `docs/historyDesign/services/auth-service/design/独立鉴权服务详细设计.md:550` | 发件人示例 `Retain the Word <no-reply@lword.online>` | `Lword <no-reply@lword.online>` |
| `services/auth-service/design/邮箱验证码注册设计.md:116,119,122` | 规范示例中的发件人、主题、正文 | 把旧品牌字样改为 `Lword` |
| `services/auth-service/internal/mail/resend.go:48,86` | 主题、正文模板含 `Retain the Word` | 改为 `Lword`，其余文案、TTL、格式不变 |
| `services/auth-service/internal/mail/resend_test.go:19,58,70` | 旧品牌期望值 | 同值改成 `Lword` |
| `docs/design/29-阅读页重设计-单图拆句与点词即查.md:37` | 顶栏示意图 `R / Retain Reader` | `R / Lword Reader`（只改文档示意，不改前端） |

`services/auth-service/design/邮箱验证码注册设计.md:31` 是日期带头的历史验收记录（当时确实用旧发件名发过测试信），保留旧名不改写；实施时在该段附近注明这是改名前记录，规范示例以表格中列出的行和本稿为准。

### 2.3 不改的内容（防误替换）

| 标识 | 为什么不改 |
|---|---|
| 前端仓库与前端代码／设计实现 | owner 明确说另一个团队正在做下一版前端，本仓库不碰 |
| GitHub 仓库名与既有链接、Go module path（`github.com/Taler97/retain-the-word/...`） | owner 会自己改 GitHub 仓库名；改 import path／URL 是另一件事，不能和本次文案一起改 |
| JWT `aud="retain-the-word"`、数据库名、表／列名、环境变量键名、路由、服务名 | 属于兼容性标识，改了会令已签发 token 或现有部署失配；本次不改 |
| `services/word-service/package.json` 的包名 `retain-word-service`、systemd unit 文件名与部署路径 | 是技术标识，不是对外展示名；unit 文件名仍叫 `retain-gateway.service` 等 |
| `lword.online` 域名、`no-reply@lword.online` 地址、验证码格式与有效期 | 已符合新品牌，无需改变 |
| 历史验收记录、Git 历史、邮件历史原文 | 事实发生过，不能重写；只改今后使用的文案 |
| 前端、`docs/api` 的 slug 标题和 `aud` 说明 | 分别是前端边界／技术标识，不改 |
| PR #118 的演示媒体文件名和媒体本体（`docs/img/demo/retain-the-word-tour.mp4`、`retain-word-*.gif`） | 文件名／路径是技术标识；本次只改 README 可见 alt 文案。媒体画面若仍显示旧版界面品牌，由下一版前端团队／后续单独更新，不在这次字符串 PR 范围内 |

### 2.4 实施与上线

1. 本稿合并后，在同一后端仓库提实现 PR：只改上表的文字、结构和测试，无 DDL、无 migration、无 API 字段与算法变更。
2. 邮件主题/正文在 auth 二进制里；`AUTH_EMAIL_FROM` 是服务器 `/etc/auth-service/auth-service.env` 的运行时配置。上线时先备份，再把该值改为 `Lword <no-reply@lword.online>`，安装新的 authd 后重启 auth-service。
3. 如同步 `/etc/systemd/system/*.service` 的 Description，则执行 `systemctl daemon-reload`；无需为注释文字 reload nginx。
4. 向真实可收件邮箱发一封验证码邮件，核对原文的发件人显示名、主题和正文；其余注册流程不变。

### 2.5 兼容性

- 无数据层改动、无接口字段改动、无 token/aud 改动，已登录用户与现有客户端不需要迁移。
- 前端下一版如何显示 Lword 由前端团队另行处理；本次不以旧前端是否已改名为验收条件。
- 最多影响邮件品牌字样和运维显示，不影响发信地址与验证码逻辑。

## 3. 影响面

| 维度 | 影响 |
|---|---|
| 表 / 列 | 不动；无 migration、baseline、seed、回放 |
| 接口 | 不动路由、schema、字段、错误码；`aud` 保持 `retain-the-word` |
| 服务 | auth-service 的邮件主题/正文模板与运行时发件人显示名；各服务 systemd Description；trainer 包描述文字 |
| 已存数据 | 无需迁移；不改账号、验证码、session 数据 |
| 文档 | 根 README、docs/README、docs/design/29 一处示意图、auth 设计稿规范示例、网关说明；docs/design/32 本稿 |

## 4. 回滚方式

- 无 SQL、无数据库快照要回滚。
- 文档／代码：revert 本设计后的实现 PR 即可（文档与邮件模板同时恢复旧名）。
- 如果已经上线：恢复上线前备份的 `/etc/auth-service/auth-service.env` 和旧版 authd，`systemctl restart auth-service`；如装过新的 unit Description，再恢复旧 unit 并 `systemctl daemon-reload`。`lword.online` 与 `aud` 不改，所以不需要回滚 token 或数据。

## 5. 验收标准

| 检查项 | 标准 | 怎么验 |
|---|---|---|
| 对外文案 | 上表列出的展示文字全部为 `Lword`；范围外的 slug、module path、aud、历史记录未被误改 | 实现后 `git diff` 与 `git grep -I -F 'Retain the Word'` 逐项核对 |
| 邮件单测 | 主题、正文、发件人期望值都是 `Lword`，其余内容与 TTL 断言不变 | `go test ./internal/mail/...`，必要时跑 auth-service 全量 `go test ./...` |
| 真实收件 | 部署后的一封真实邮件 `From` 显示为 `Lword <no-reply@lword.online>`，主题和正文为「你的 Lword 注册验证码」 | 用测试邮箱收码，读原始邮件头与正文 |
| 运行时配置 | 线上环境发件人已改为新显示名，服务健康 | 只读核对 env 的 `AUTH_EMAIL_FROM` 值、auth-service `active`、`/auth/healthz` 200 |
| 边界 | 前端仓库没有改动；GitHub 仓库名/链接、JWT aud、数据库、接口字段未改 | 实现 PR diff + 定向 grep |
| 文档链接 | 新增/改动的相对链接可达 | 相对链接检查脚本通过 |
