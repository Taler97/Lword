# 04 · 后端开发手册

> 团队 2 人。目标：P0 跑通「抽词 → 学习 → 复习 → 阅读 → 算生词率」闭环。

## 1. 分工

| 工程师 | 服务主线 | 说明 |
|---|---|---|
| A | auth-service、user-service、srs-service、train-service、stats-service（含离线 trainer） | 主流程：先让每天学习复习跑起来，后期接训练和统计 |
| B | word-service、read-service | 内容与阅读：先灌词条和文章，再做画布标注和生词率 |

两条线交汇在 3 个接口，**开工前先定好入参出参**：
1. A 的 srs 调 B 的 word 取词详情
2. B 的 read 调 A 的 srs 查学习状态（判定生词）
3. A 的 train 读 A 的 srs 复习记录（同线，内部约定）

## 2. 联调顺序（严格按依赖，避免互相等待）

```
第 1 步：auth-service 起（注册登录 + token 签发/JWKS）
   ↓  A 完成
第 2 步：word-service 先起（灌 2000 高频词 + 词形归一）
   ↓  B 完成，对外接口可 mock 返回
第 3 步：user-service 起（用户设置；设置行按已验签 access token 的数值 sub 懒建）
   ↓  A 完成
第 4 步：train-service 起（P0：参数从 seeds 灌入 + compute 按 06 实现真实公式）
   ↓  A 完成
第 5 步：srs-service 起（调 word 取词、调 train 算间隔）—— 主流程打通
   ↓  A 完成
第 6 步：read-service 起（调 word 归一、调 srs 查状态、算生词率）
   ↓  B 完成
第 7 步：stats-service 起（P0 已实现并部署；验收见 docs/core/05 §1.10）
```

当前已上线端口（B 机 systemd，默认仅回环）：auth-service `8001`、user-service `8002`、srs-service `8003`、word-service `3002`、read-service `3003`、train-service `8005`、stats-service `8004`；网关 `:80` 对外分流 `/auth/*`、`/users/*`、`/srs/*`、`/words/*`、`/read/*`、`/stats/*`，train 不经网关。word/read/train/stats 于 2026-12-16 上线，验收与仍阻塞项见 [docs/core/05 §1.9](https://github.com/Taler97/retain-the-word/blob/cf8224d0c2447faf5354a6f0fc1cde70eb62062a/docs/05-progress.md#19-wordreadtrain-上线与四服务真实链路验收2026-12-16)、[§1.10](https://github.com/Taler97/retain-the-word/blob/cf8224d0c2447faf5354a6f0fc1cde70eb62062a/docs/05-progress.md#110-stats-service-p0-实现上线与真实数据验收2026-12-16)；stats 的 P0 只含 today/learning curve，P1 forecast 未实现，reading/model effect 仍阻塞。2026-12-16 另做含 stats 的全链路联调（110 条断言全部符合预期，也发现 2 个尚未修复的缺陷 B-17/B-18），口径与证据摘要见 [docs/core/05 §1.11](https://github.com/Taler97/retain-the-word/blob/cf8224d0c2447faf5354a6f0fc1cde70eb62062a/docs/05-progress.md#111-全链路联调验收2026-12-16)；生词本已实现上线完成 69 项验收，见 [§1.13](https://github.com/Taler97/retain-the-word/blob/cf8224d0c2447faf5354a6f0fc1cde70eb62062a/docs/05-progress.md#113-srs-service-生词本实现上线与真实数据验收2026-12-16)；各服务环境变量和启动命令以该服务 README 为准。

> 前端接入从 [09-前端接入索引](09-前端接口冻结清单.md) 开始（只作导航；字段权威仍是 [docs/core/02](02-api-contract.md)，缺口与联调限制见 [docs/core/05 §3](05-progress.md#3-阻塞项)）。

**交汇接口先 mock 后替换**：B 的 word 接口先用假数据返回，A 的 srs 不阻塞；反之亦然。

## 3. 每个服务的交付物

**不在这里写。** 各服务的 P0 交付清单见各自 README 的「P0 交付」一节：`services/<service>/README.md`。

本手册只保留**分工（§1）**、**联调顺序（§2）**、**验收标准（§4）**、**工程规范（§5）**——这些是跨服务的，与服务无关。

> 为什么挪走：同一份交付清单在公共文档和服务文档各写一遍，必然漂移。这次 `train-service` 的
> 「参数是数据还是硬编码」就在两处说法不同，靠人肉比对才发现。分层规则见 [AGENTS.md](../../AGENTS.md) §3.1。

## 4. P0 完成的判定标准

1. 新用户注册 → 选词书 → 抽 20 个新词 → 学完 → 次日看到复习队列 → 评分后下次间隔由 train 算出（2026-12-16 已真实跑通；见 docs/core/05 §1.9、§1.11）
2. 打开一篇文章 → 看到生词率报告 → 画布上高亮/便签 → 划词查词 → 加入生词本 → 收藏自动成为后续新建每日计划的新词优先候选（到期复习先排，单次最多 N/2 个；今天已生成的计划不改，不保证次日）→ 当次学完后按既有首评次日复习进入 FSRS 复习队列（2026-12-16：前半已验证，加生词本的 srs 501 已解除，经网关真实验收见 docs/core/05 §1.13；2026-12-24 owner 批准 [31 设计稿](../design/31-生词本接入学习闭环设计稿.md) 并完成自动候选实现，待部署验收；历史验收见 §1.11）
3. 两条线独立部署，任一服务挂掉不影响其他服务（word 挂了 srs 仍能复习已缓存的词；compute 挂了 srs **降级**——不推进间隔、次日重试，并如实记录 `model_kind`，见 [07](07-fsrs-architecture.md) §7；2026-12-16 已真实验证 word 停机仍复习、train 停机降级不推进，见 docs/core/05 §1.9、§1.11）

## 5. 工程规范

### 5.1 配置
- 各服务独立配置文件，服务间地址走环境变量 / 服务发现
- 签名私钥只在 `auth-service`；资源服务只配置 JWKS 公钥/`iss`/`aud`；service client 凭证按服务下发，不进仓库。资源服务用验签后的用户 token 数值 `sub` 确定 `user_id`，内部读取走 service token 和 scope；`X-User-Id` / `X-Service` / `X-Internal-Token` 不是凭证。

### 5.2 数据库
- 7 个库，绝不跨库
- DDL 变更走 migration，禁止手改
- 详见 [03-db-schema.md](03-db-schema.md)，实际基线见 [../db/README.md](../../db/README.md)

### 5.3 测试
- 交汇接口必须有契约测试（请求/响应样例固定）
- train.compute 必须有单测覆盖三态→间隔映射
- read 生词率计算必须有单测（含词元去重边界）

### 5.4 禁止事项
- 禁止 srs 实现任何 FSRS 公式（不可用时降级，不做本地兜底）
- 禁止 trainer 直连数据库；参数只能经 `train-service` 落库
- 禁止服务间直连对方数据库
- 禁止用字符串传数值、传布尔
- 禁止对外暴露 bigint 自增 ID
- 禁止资源服务自行签发 token 或复制另一份解码规则；统一按 auth-service 的验签规范执行

## 6. 分支与提交流程

- `main`：受保护，只接受 PR
- 功能分支：`feat/<service>-<desc>`，如 `feat/srs-layered-draw`
- 提交信息：`<type>(<service>): <desc>`，如 `feat(word): 词元归一接口`
- PR 至少 1 人 review（2 人团队互相 review）

## 7. 关键决策快照（已确认，禁止随意改）

1. 抽词：分层随机 5:3:2，层抽空顺延，跨天去重
2. 首评进队：次日起复习，当天不复习
3. 生词率：词元去重单一口径
4. 阅读画布：P0 完整工具集
5. 个性化门槛：300/80/14（Beta）、1000/200/30（正式），验证优于通用才启用
6. FSRS 唯一调度权威；掌握度只做展示
7. 三态映射：独立答对→Good/Easy，提示通过→Hard 清计数，未通过/L3→Again
8. 账号与鉴权归 `auth-service`；`user-service` 只管设置；资源服务只验签，不再有 `X-User-Id` / `X-Service` 直通
