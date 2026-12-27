# 01 · 服务架构

## 1. 服务划分核心原则

1. **单一数据归属**：每个业务概念只属于一个服务，其他服务只能通过接口读，不能直接读写其库。
2. **调度权威唯一**：FSRS 的参数与算法只有一份，间隔计算只在 `train-service`（`srs-service` **不实现任何公式**）；`srs-service` 是学习/复习记录的唯一写入者，`train-service` 只读不写。训练本身是**离线批处理**，跑在 GPU 机，不在服务拓扑里——见 [07-fsrs-architecture.md](07-fsrs-architecture.md)。
3. **不跨库、不共享 DB**：7 个服务 7 个库，没有跨库外键，没有跨库 JOIN。
4. **内容与状态分离**：`word-service` 只管词条内容，不管任何用户级学习数据；`srs-service` 只管学习状态，不存词条正文。

## 2. 三个内容域与服务映射

| 内容域 | 服务 | 管什么 | 不管什么 |
|---|---|---|---|
| 单词（内容） | word-service | 词条、词形、词关系、例句 | 学什么、何时复习 |
| 学习 / 复习（调度） | srs-service + train-service | 抽词、会话、FSRS 调度；参数管理与模型启用（训练在离线 trainer） | 词条内容、文章 |
| 阅读（输入） | read-service | 文章、标注、生词率 | 词条生产、复习调度 |

支撑服务：`auth-service`（账号/鉴权）、`user-service`（设置）、`stats-service`（聚合报表）。

## 3. 依赖拓扑

```
   ┌──────────────────────────────┐
   │ srs / word / read / train /  │
   │ stats / 离线 trainer          │
   └──────────────┬───────────────┘
                  │ JWKS 验签 / 取 service token
                  ▼
        ┌──────────────┐
        │ auth-service │
        └──────────────┘

   ┌──────────────┐  设置读写     ┌─────────────┐
   │ user-service │◄─────────────│ srs-service │
   └──────────────┘               └─────────────┘

   （学习/内容域调用关系）
   ┌───────────┐     ┌─────▼──────┐     ┌──────────────┐
   │word-service│◄────│ srs-service│────►│train-service │
   └─────┬─────┘     └─────┬──────┘     └──────┬───────┘
         │                 │ 取复习记录         │ 算间隔
         │ 取词义/词元归一  ▼                   │
         │           ┌─────────────┐          │
         └──────────►│ read-service│◄─────────┘
                     └──────┬──────┘
                            │ 统计数据
                            ▼
                     ┌─────────────┐
                     │stats-service│ （只读聚合）
                     └─────────────┘
```

调用方向（箭头 = 调用方 → 被调用方）：

- `srs-service` → `word-service`（抽词后取详情）、`train-service`（评分后算下次间隔）
- `read-service` → `word-service`（词元归一、取词义）、`srs-service`（查学习状态判定生词）
- `trainer`（离线，GPU 机）→ `srs-service`（只读导出复习记录）、`train-service`（回传 `model.json`）
- `stats-service` → `srs-service`（P0 只读 `reviews/export` + `states/batch` 做实时聚合）；对 read/train 的聚合在 P1/P2 尚未立契约，见 [stats 设计稿](../historyDesign/services/stats-service/design/stats-service-设计稿.md)
- 所有资源服务 → `auth-service`（JWKS 验签公钥 / 用 service client 凭证换 service token）
- `srs-service` → `user-service`（读设置、写 `current_book_uid`；用户路由透传用户 token，内部读取走 service token）

**反向依赖一律禁止**：`word-service` 不调 `srs-service`；`train-service` 不写 `srs-service`；`read-service` 不写 `srs-service` 的表（生词本只调 `srs-service` 的接口；2026-12-16 起 read 用自身 service token 调 internal add，见[生词本设计稿](../historyDesign/services/srs-service/design/srs-notebook-设计稿.md)）。

## 4. 服务总览

| 服务 | 库 | 自有数据 | 对外接口数（P0） |
|---|---|---|---|
| auth-service | svc_auth | 账号、会话、service client、token 签发/JWKS | 10（含可选 introspect） |
| user-service | svc_user | 用户设置、模型状态 | 4 |
| word-service | svc_word | 词条、词形变化、词关系、例句 | 7 |
| srs-service | svc_srs | 词书绑定、学习状态、复习记录、会话、生词本 | 16 |
| train-service | svc_train | 参数、compute、模型启用 | 7 |
| read-service | svc_read | 文章、词元索引、画布标注 | 11 |
| stats-service | svc_stats | P0 不落库（旧 `daily_snapshots` 预留不读不写），只读 SRS 实时聚合 | 2（P0：today/learning curve 已交付） |

## 5. 边界红线（死规定）

- `auth-service`：**账号与 token 的唯一权威**；其他服务不自行签发 token、不复制另一份解码实现；`X-User-Id`、`X-Service`、`X-Internal-Token` 不再作为凭证。
- `srs-service`：**绝对不能**实现 FSRS 公式；必须调 `train-service.compute`，不可用时**降级**（不推进间隔），见 [07](07-fsrs-architecture.md) §7。
- `word-service`：**绝对不能**存任何用户级数据（学习状态、生词本、复习记录）。
- `read-service`：**绝对不能**直接写 `srs-service` 的表；加生词本只调 `srs-service` 的接口（2026-12-16 已实现并部署：read 用自身 service token 调 internal add，scope `srs:notebook:write`，不再透传用户 Authorization，见[生词本设计稿](../historyDesign/services/srs-service/design/srs-notebook-设计稿.md)）。
- `train-service`：**绝对不能**写学习记录或复习记录；它是纯计算服务，且是 `svc_train` 的唯一写者。
- `trainer`（离线训练程序）：**绝对不能**连数据库；只能产出 `model.json`，经 `train-service` 落库。
- `stats-service`：**绝对不能**产生可写数据、不能触发业务动作。

## 6. 跨服务公共数据结构

详见 [02-api-contract.md](02-api-contract.md) 第 1 节。三个跨服务复用的 JSON 形状：

- `WordRef`：词的简版引用（id、拼写、音标、简释、掌握状态）
- `LearningState`：用户对某词的学习状态（未学/学习中/熟悉/已掌握、连续无提示答对次数、下次复习时间）
- `FSRSInterval`：`train-service.compute` 的返回（下次间隔、新稳定度、预测保留率）
