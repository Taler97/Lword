# 07 · FSRS 训练 / compute 架构决策

> **决策记录（ADR）。日期 2026-12-11。本文是这次讨论的最终结论**——其他文档里与之冲突的旧表述，一律以本文为准（已同步修正 01/02/03/04/06）。

## 1. 结论

1. **训练与 compute 拆成两个部署单元**：trainer 离线跑在 GPU 机；compute 常驻在 B 机。
2. **两端都是 Python**，FSRS 公式只有一份实现（共享 `core/`）。
3. **`svc_train` 只有一个写者**：`train-service`。trainer 只产出 `model.json`，**不连数据库**。

## 2. 部署形态

![FSRS 训练与 compute 分离部署](../img/fsrs-deploy.png)

## 3. 为什么分开

| 维度 | trainer | compute |
|---|---|---|
| 位置 | GPU 机（离线） | B 机（常驻） |
| 频率 | 每 30 天或数据 +30% | 每次评分 |
| 耗时 | 分钟级 | 微秒级 |
| 依赖 | PyTorch | 无（纯算术） |
| 失败影响 | 没人受影响，下次再训 | 需要的评分 fail-closed，不写半成品（见 §7） |

三条硬理由：

1. **B 机装不下 PyTorch**。2 vCPU / 1.3 GB 可用内存，torch 装完 1–2 GB，一跑就 OOM 把 sshd 一起带走（`B机连接手册` 第 8 节红线）。
2. **生命周期差 4 个数量级**。把分钟级的批处理塞进微秒级的常驻服务，等于让保洁阿姨用会议室。
3. **故障隔离**。训练崩了不能影响任何人复习；这条在合并方案里做不到。

## 4. 单一写者（`svc_train` 是参数权威源）

**定义**：每张表只有一个进程能改。参数是**状态**（要版本化、要回滚、要追溯），不是中间结果。

| 表 | 库 | 唯一写者 | 谁读 |
|---|---|---|---|
| `fsrs_params_universal` | svc_train | `train-service` | compute |
| `user_fsrs_models` | svc_train | `train-service`（经 `models/import` + `model/switch`） | compute |
| `training_tasks` | svc_train | `train-service` | stats |
| `learning_states` | svc_srs | **`srs-service`** | stats；compute 不碰 |
| `review_records` | svc_srs | **`srs-service`** | trainer 只读导出、stats |
| `study_plans` / `study_items` / `study_attempts` | svc_srs | **`srs-service`** | stats 只经 internal attempts export 只读 |

**为什么不让 trainer 直连库**（哪怕网络通了也不行）：

1. **原子性**：参数和 `training_tasks`（RMSE、数据量、跨度）必须同一个事务落库，否则会留下"有模型、查不到它是哪次训的"
2. **校验**：21 个 float 要按 `LOWER/UPPER_BOUNDS` 校验长度和范围；训练代码一个 bug 吐出 19 个权重，直接写库就是线上 500
3. **状态机**：写入必须 `is_active = false`，启用是另一次动作，中间要人看 RMSE。这套流转得有单一入口
4. **权限最小化**：trainer 只拿一个 service token，不拿数据库口令

反例（三个真实会踩的坑）见 §8。

## 5. 数据流

```
① 数据出去：trainer → GET /srs/internal/reviews/export（只读）
② 参数回来：trainer → POST /train/internal/models/import → train-service 落库
③ 启用：   人工/定时 → POST /train/fsrs/model/switch
```

- **通道**：P2 初期用 scp / oss-relay 手工传 `model.json`，跑顺了再上反向隧道。不要一上来就设计自动编排。
- **鉴权**：trainer 是外部机器，使用独立的 service client 凭证向 `auth-service` 换短时 **service token**（`token_use=service`，需要 scope `srs:reviews:export` / `train:model:import`），请求头 `Authorization: Bearer <service token>`；不走用户 token，也不使用 `X-Service` 头。
- **导出字段白名单**：`user_id / word_id / rating / hint_level / reviewed_at / interval_before / interval_after / stability_before / stability_after`。**不含 email、nickname 等用户画像字段**——训练不需要，就不让它出机器。

## 6. 契约增量

新增 `POST /train/internal/models/import`，字段定义见 [02-api-contract.md](02-api-contract.md) §5.2。

`model.json` 形状：

```json
{
  "user_id": "u_000001",
  "algorithm": "FSRS-6",
  "weights": null,
  "holdout_rmse": 0.2312,
  "baseline_rmse": 0.2487,
  "review_count": 431,
  "word_count": 96,
  "span_days": 15,
  "data_until": "2026-12-15T20:00:00.000Z",
  "git_sha": "9a0f81f",
  "trained_at": "2026-12-16T02:14:00.000Z"
}
```

> `weights` 实际为 21 个浮点数，这里用 `null` 占位，避免文档中出现不合法的 JSON。

`import` 只负责"存成候选"，**不负责启用**。启用永远走 `model/switch`，这样回滚就是再切一次。

## 7. compute 不可用时的 fail-closed 策略（v3 取代旧降级提交）

**旧约定**（04-dev-handbook §4）："train 挂了 srs 用默认参数兜底"。
**问题**：兜底要求 srs 自己实现公式，等于公式有两份，而且兜底会用**通用参数**悄悄绕过用户的专属模型，污染 `model_kind`。

**新约定（统一流程 v3）**：正常 `answer` 只写 pending `study_attempts`（`choice=unknown|known`，`review_record_id=NULL`）并返回详情，不调 compute。使计划 `answered_count == total_items` 的最后一条 answer 在同一事务里，用一次 `POST /train/fsrs/compute-batch` 提交该 plan 的全部 pending attempts；部分完成由 srs 午夜 sweeper 在 plan 时区的下一当地日 00:00 提交已完成子批（`enter` 到期补结）。compute 超时、失败、缺结果或返回空/非法 `new_stability`/`new_difficulty` → srs **fail-closed，不在本地计算**：整批不写 `review_records`、不更新 `user_words`、不回填 `review_record_id`，返回 `503/90002`。若失败发生在最后一条 answer 的事务内，整条 answer（attempt/计划项等）回滚，客户端以**同一 `operation_id`** 同载荷重试（失败不占幂等键）；sweeper 失败则保留 pending 下轮重试。`choice=instant`（秒了）跳过并进入秒杀名单（可逐词恢复），永不调 compute。

| 项 | compute 不可用时 |
|---|---|
| `user_words` / `learning_states` | 不变，不写空 S/D，不假装评分成功 |
| `next_review_at` | 不变；不把队列推到次日 |
| `review_records` | 不写；旧降级行没有 `degraded` 列，不能用 interval 相等猜 |
| `study_attempts` | 之前已接受的 pending attempt 保留；触发结算的最后一条 answer 事务回滚，不留新 attempt |
| 计划项 / 队首 | 不改；该批 pending 项仍为 `showing_detail`，成功才回填并推进；末条 answer 失败时整条回到 `waiting_answer` |
| 不依赖 compute 的动作 | `choice=instant` 秒了与 `POST /study/next`（只置 done）永不调 compute；非末条 answer 只写 pending |

这样失败不会污染训练样本、不会把「没保存」当成功，且**公式永远只有一份**。

> 代价：compute 长时间不可用会卡住该批结算（末条 answer 返回 503、sweeper 保留 pending 重试）。前端看到 503/90002 用同一 `operation_id` 重试。B 机上 compute 与 srs 同机回环，可用性由 systemd 自愈保证，比写两份公式或静默降级更可控。

## 8. 三个反例（为什么单一写者不是官腔）

**反例 1 · trainer 直连库**：参数写进去了，但 `training_tasks` 没写（脚本中途 OOM）。三周后想回滚，发现没有历史版本，也查不到这 21 个数是哪天、用多少数据、在哪个 git 版本上训的。

**反例 2 · srs 本地兜底**：train-service 重启 3 秒，srs 用通用参数算了一批，却仍把 `model_kind` 记成 `personalized`。训练集里混进不来自该模型的记录，且无人察觉。

**反例 3 · 别处改 `is_active`**：图省事在 srs 里跨库 `UPDATE svc_train.user_fsrs_models SET is_active = true`。两个进程改同一个状态位，互相覆盖、没有审计。

## 9. 对既有红线的影响

| 原表述 | 新表述 |
|---|---|
| "FSRS 的间隔计算只在 train-service" | **保留**，含义是"只有一份实现、一个写者"，不是"只有一台机器" |
| "srs 绝对不能硬编码 FSRS 间隔算法" | **保留并强化**：srs 不实现任何 FSRS 公式；v3 compute-batch 不可用时 fail-closed 503，不降级落库 |
| "train-service 绝对不能写学习记录" | **保留**，且 trainer 更严格——连数据库都不连 |

## 10. 遗留待办

| 编号 | 事项 | 归属 |
|---|---|---|
| B-9 | `user_fsrs_models` 缺 `training_task_id` 和 `algorithm_version`，模型↔训练任务只能靠时间猜 | 需 migration |
| X3 | `GET /srs/internal/reviews/export` 的分页、时间窗、（用户列表）未定义 | 02 §4.1 |
| — | 黄金用例目前无官方实现交叉验证（环境装不上 `fsrs` 包），等 CI | 06 §9 |
