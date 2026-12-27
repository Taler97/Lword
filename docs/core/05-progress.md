# 进度看板

> 最后更新：2026-12-27 ｜ 维护：A / B 两人共同
>
> **只记未完成的事。** 完成或上线后就从这里删掉；结果和验收证据留在对应的 PR、README 和 Git 历史。接口字段以 [02-api-contract.md](02-api-contract.md) 为准。
>
> 被清理的历史验收与 §1.x 旧编号见 [清理前快照](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md)（2026-12-24）。

## 1. 未完成

| 事项 | 线 | 状态 / 下一步 |
|---|---|---|
| 生词本接入学习闭环 | A | 设计 PR #113 已合并（[设计稿](../design/31-生词本接入学习闭环设计稿.md)）；后端实现 PR #122 已合并（2026-12-25），尚未部署；前端文案另仓 PR #4 待评审。部署后，收藏自动进入后续新建计划的新词优先候选（到期复习先排，单次最多 N/2；今天已生成计划不改，不保证次日），无 DDL。 |
| 换书后同日重置今日计划 | A | PR #109 设计已合并；实现 PR #121 已合并（`study_plans.round_no/superseded_at`、单当前计划约束、轮次感知读取/跨轮结算、`POST /books/{book_id}/switch` 默认关的开关、测试与文档）；migration 未应用，待按设计稿 §2.10 维护窗口或 expand/contract 发布；开 flag 前还须单独完成设计稿 §2.9 的已认证用户级限流；前端另仓 PR #6 待评审。 |
| read-service grammar-v3 后端 | B | PR #103 已合并，未部署；线上仍是 grammar-v2。 |
| word-service 学习入口频段轻量读取 | B | PR #94/#95 已合并，未见部署记录，不视为已上线。 |
| monitor-service | A | 设计 PR #108 已合并；代码和 DDL 未开始，DDL 须 owner 明确同意（B-24）。 |
| stats-service P1/P2 | A | P1 forecast 未实现；reading / model effect 缺可信数据源（B-16）。 |
| 离线 trainer 集成与部署 | A | PR #115 已合并，仅完成开发机合成验证；真实 SRS / train-service 联调、模型导入与部署未做，B 机不跑训练；公式镜像路线见 B-26。 |
| 迁移工具 | 双方 | 🟡 仍以手写 SQL + 定期 squash 为主；Alembic / goose / node-pg-migrate 尚未接入。 |
| 邮箱验证码注册上线 | A | PR #116 已合并，未部署（auth_email_codes migration、网关限流、后端配置）；前端另仓 PR #3 已合并；真实 Resend 收件与生产验收未做。 |
| 新用户词汇清单测试 | A | 设计 PR #111 已合并；后端实现 PR #120 已合并（2026-12-25），尚未部署（owner 2026-12-24 明确批准数据层；新增 `vocab_checklist_states` 迁移 `202612242330__srs__vocab_checklist_states.sql`，提供 `/srs/word-checklist*` 与 `/srs/quick-known/{word_id}/restore`；`SRS_WORD_CHECKLIST_ENABLED` 默认关；迁移未部署）；前端配套另仓 PR #5 待评审。 |
| 手机端 Reader 纯阅读与手势 | B | PR #110 设计已合并（docs/design/29 §2.7），未实现；相关今日学习首页与手机端阅读/词汇体验重做见前端另仓 PR #7（待评审）。 |
| 对外品牌改名 Lword | 双方 | owner 已定方向；[设计稿](../design/32-对外品牌改名-Lword.md) 已随设计 PR #119 合并（2026-12-24），尚未实施；前端不动，GitHub 仓库已改名为 Lword。 |

## 2. 未合并 PR

截至 2026-12-27，后端无待评审 PR；以下为独立前端仓库待评审 PR：

| PR | 内容 | 状态 |
|---|---|---|
| 前端 #4 | 生词本收藏优先新计划文案与提示 | OPEN，待评审 |
| 前端 #5 | 接入新用户词汇清单与秒杀逐词恢复 | OPEN，待评审 |
| 前端 #6 | 接入换书重置与今日一轮确认 UI | OPEN，待评审 |
| 前端 #7 | 重做今日学习首页和手机端阅读与词汇体验 | OPEN，待评审 |

## 3. 阻塞项

只列仍需处理的项；已解除的编号直接删除。

| 编号 | 阻塞项 | 卡住谁 | 需要谁 / 下一步 | 状态 |
|---|---|---|---|---|
| B-3 | 生词率推荐区间冲突：PRD 4.1 说 2–5% 优先，4.3 又说 ≤3% 是“轻松” | read 排序 | 产品拍板 | ⛔ 未决 |
| B-6 | 一个词形可命中多个词（`saw`/`left`/`wound`）；设计给 normalize 的 `best` + `matched[]` 消歧，契约未改 | read 生词率 / word 归一 | B 线：评审后改 [02](02-api-contract.md) §3 | 🚧 待评审 |
| B-9 | `user_fsrs_models` 缺 `training_task_id` / `algorithm_version`，模型与训练任务无法追溯 | P2 模型追溯 | A 线：先审批一次 migration | ⛔ |
| B-16 | stats 旧快照无时区键；read 不写 `reading_logs`、SRS 无 `degraded`，`/stats/reading`、`/stats/model/effect` 无可信数据源；P1 forecast 仅冻字段 | stats P1/P2 | A 线 + 上游补数后立契约 | 🟡 P0 已上线，P1/P2 未交付 |
| B-17 | user-service 设置响应的 `updated_at` 曾把 Asia/Shanghai 墙钟标成 UTC（2026-12-16 发现） | 前端显示/比较时间 | A 线：确认修复并补验证 | ⛔ 未关闭 |
| B-18 | 首评偶发 `degraded:true`（`w_00000892`，S/D=null）；v2 已删空 S/D 降级路径并改 fail-closed，2026-12-18 后未复现 | srs 首评质量 | A 线：保留观察，有复现再查 | 🟡 保留观察 |
| B-20 | 网关 TLS 配置尚未回仓库，仍无 CORS 响应头/OPTIONS，异源浏览器不能直连 | 正式上线 / 远程联调 | owner：CORS 白名单；A 线：把已上线 HTTPS 配置同步回仓库 | 🟡 HTTPS 已上线，CORS 未决 |
| B-21 | 网关 `client_max_body_size` 已调到 256k 并 reload；没有专门测 413 信封 | 大画布保存 | A 线网关 | 🟡 待补 413 实测 |
| B-24 | monitor 设计 v2 已合并（#108）：`svc_monitor` 6 表、`svc_auth.login_events`、访问日志与公网 `/admin/`；DDL 尚未按数据层流程获批 | 运营监控实现排期 | owner 另行明确同意 DDL | 🚧 已设计，未实现 |
| B-26 | trainer 公式镜像与 [07 §1](07-fsrs-architecture.md) 的共享 core/ 要求不一致：当前无 core/，B 机不能装 PyTorch；暂用 torch 镜像 + parity test 护栏 | trainer 实现评审 / 后续公式维护 | owner：接受护栏或先补共享 core | 🟡 待评审 |

## 4. 更新规则

1. 只记未完成、待评审、仍阻塞的事；完成或上线后直接删掉该行，并把证据留在对应 PR / README。
2. 一个 PR 只改自己负责的服务那几行。
3. 新发现的阻塞当场写进第 3 节。
4. 每周五对一次：删已完成、清待评审、补新阻塞。
