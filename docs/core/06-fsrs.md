# 06 · FSRS 调度规格

> 本文是 `train-service.compute` 的唯一算法说明，也是 srs 与 train 的接口依据。
> 参数集见 [seeds/01_fsrs_params_universal.sql](../../seeds/01_fsrs_params_universal.sql)，已灌入 `svc_train`。
> 权威来源：[py-fsrs `scheduler.py`](https://github.com/open-spaced-repetition/py-fsrs/blob/main/fsrs/scheduler.py)（FSRS-6）。

## 1. 职责边界

- `train-service` 只做 **FSRS 数学**：给定旧状态 + 评分，返回新状态与间隔。
- **入队规则归 `srs-service`**：包括「首评当天不进队列、次日起才复习」这条产品决策。
- 两端都不得各自拍一套公式；本文与 `seeds/` 是唯一事实来源。
- 训练是**离线批处理**（GPU 机），compute 是常驻服务（B 机），两者都 Python、共享同一份公式。
  部署形态与「参数只有一个写者」的规则见 [07-fsrs-architecture.md](07-fsrs-architecture.md)。

## 2. 参数集

`svc_train.fsrs_params_universal` 中 `version = 1` 的那一行：

| 键 | 值 | 说明 |
|---|---|---|
| `algorithm` | `FSRS-6` | |
| `weights` | 21 个浮点，见下 | py-fsrs `DEFAULT_PARAMETERS` 原值 |
| `desired_retention` | `0.9` | 目标保留率 |
| `maximum_interval` | `36500` | 间隔上限（天） |
| `enable_fuzzing` | `false` | P0 关掉，保证契约测试可复现 |
| `no_same_day_review` | `true` | 呼应「首评次日起复习」 |

权重（下标 `w[0]`…`w[20]`）：

```
0.212, 1.2931, 2.3065, 8.2956, 6.4133, 0.8334, 3.0194, 0.001, 1.8722,
0.1666, 0.796, 1.4835, 0.0614, 0.2629, 1.6483, 0.6014, 1.8729, 0.5425,
0.0912, 0.0658, 0.1542
```

**换参数集 = 插入 `version + 1` 的新行**，不覆盖旧行，`enabled_at` 即生效时间。

## 3. 派生常量

```
DECAY  = -w[20]                    = -0.1542
FACTOR = 0.9^(1/DECAY) - 1         = 0.9803464944
```

这里的 `0.9` 是**曲线标定值**（curve retention），**不是** `desired_retention`。它表达的是稳定度的定义：
经过天数 `t` 恰好等于 `S` 时，召回率为 `0.9`。**调整目标记忆率不该扭曲记忆曲线本身**——
`desired_retention` 只参与 5.6 的「稳定度 → 间隔天数」换算。

实现自检：算出来的 `FACTOR` 必须等于 `0.9803464944`（误差 < 1e-9），否则说明权重或标定值读错了。

## 4. 状态量

| 量 | 含义 | 落到哪 |
|---|---|---|
| `S` stability | 记忆稳定度，单位**天** | `learning_states.stability` |
| `D` difficulty | 难度，范围 `[1, 10]` | `learning_states.difficulty` |
| `R` retrievability | 当前保留率 `[0,1]` | `learning_states.retrievability` |

`G` 是 FSRS 评分，取整数 `1..4`：`1=again 2=hard 3=good 4=easy`。

## 5. 公式

### 5.1 初始状态（首评）

```
S0(G) = w[G-1]                        下限 0.001
D0(G) = w[4] - e^(w[5]·(G-1)) + 1      夹到 [1, 10]
```

**注意**：5.5 的均值回归里要用**未夹取**的 `D0(4)`（等于 `-4.7723`），别复用夹取后的值。

### 5.2 保留率

```
R(t, S) = (1 + FACTOR · t / S) ^ DECAY      t = 距上次复习的天数，负数按 0
```

### 5.3 回顾成功（G ∈ {2,3,4}）

```
HP = (G == 2) ? w[15] : 1
EB = (G == 4) ? w[16] : 1
S' = S · (1 + e^w[8] · (11 - D) · S^(-w[9]) · (e^((1-R)·w[10]) - 1) · HP · EB)
```

### 5.4 遗忘（G == 1）

```
S_forget  = w[11] · D^(-w[12]) · ((S+1)^w[13] - 1) · e^((1-R)·w[14])
S_short   = S / e^(w[17]·w[18])
S'        = min(S_forget, S_short)
```

### 5.5 难度更新

```
ΔD      = -w[6] · (G - 3)
damped  = (10 - D) · ΔD / 9
D'      = w[7] · D0(4)_未夹取 + (1 - w[7]) · (D + damped)
```

最后把 `D'` 夹到 `[1, 10]`。

### 5.6 间隔

```
I = round( (S' / FACTOR) · (desired_retention^(1/DECAY) - 1) )
I = clamp(I, 1, maximum_interval)
```

**恒等式**：`FACTOR` 按固定的标定值 `0.9` 定义（见 §3），所以仅当 `desired_retention = 0.9` 时，
式中的 `desired_retention^(1/DECAY) - 1` 与 `FACTOR` 相等、互相抵消，**`I = round(S')`**。

实现可以照此简化，但必须留注释写明「前提是 desired_retention = 0.9」。
**单测要保留一条「改变 desired_retention 会改变间隔」的用例**——把 retention 提到 0.95 要求记得更牢，
间隔必须变短；如果简化写法写死了，这条测试会红。

## 6. 评分映射（2026-12-19 统一学习流程 v3）

FSRS 的评分仍是四档 `again / hard / good / easy`（G=1..4）；统一流程对**所有词**用同一张单词卡和三个选择：**秒了 / 不认识 / 认识**。评分不是用户直接按四个键，而是由 `choice + elapsed_ms` 派生后存到 `study_attempts.rating`，结算时原样送 compute。阈值以 `StudyView.timing` 为唯一事实来源（`answer_limit_ms=10000`、`known_easy_before_ms=2000`、`known_good_before_ms=5000`）；`elapsed_ms` 由前端从可操作起用单调时钟量，封顶 10000。

| 用户选择 | `choice` | `elapsed_ms`（整数 ms） | FSRS 评分 / G | 说明 |
|---|---|---|---|---|
| 秒了 | `instant` | 0–10000 | **无 rating**，不进 compute | `stage=quick_known`、`rating=NULL`；跳过并进入秒杀名单（可逐词恢复），计当天一项完成 |
| 不认识 | `unknown` | 0–10000 | `again` / 1 | 正常待结批 |
| 认识 | `known` | 0–1999 | `easy` / 4 | 2 秒前 |
| 认识 | `known` | 2000–4999 | `good` / 3 | 2 秒到 &lt;5 秒 |
| 认识 | `known` | 5000–9999 | `hard` / 2 | 5 秒后、未到 10 秒 |
| 认识 | `known` | 10000 | `easy` / 4 | 到点不记 good/hard，只出 easy |

- **10 秒到点不自动提交**：到点停表但仍可点三个按钮；认识且 `elapsed_ms=10000` → easy，不认识 → again，秒了仍退出。到点后不再产生 good/hard；没有「超时自动 again/unknown」的隐式提交。第一次点选才提交并锁定；服务端不强制截止/不防作弊，刷新未答卡重新计时。所有 choice 都允许 10000；`elapsed_ms` 必须是 JSON 整数 0..10000（不是字符串/浮点/布尔）。
- **首评也接受 easy**：`first_recall` 允许 again/hard/good/easy 四档（v2 的三档限制已撤销），首评 easy 的黄金值为 S0=8.2956、D0=1.0000。**复习 again 也调 compute** 并写 `review_records`、不进当天队尾重做。
- **提示退役**：统一流程没有 hint 按钮/等级，新写 `hint_level` 恒为 `none`、`total_hints` 不增加；旧 `l1/l2/l3` 收窄评分与 `learn-complete` 仅保留历史数据可读，不再产生。v2 的 `unknown/vague/known` 自评与 `initial_self_eval` 不再写。
- `choice → stage/rating` 由 DB 的 `study_attempts_choice_rating_check` 再校验一次（见 [docs/core/03 §3.5](03-db-schema.md)）；`instant` 必为 `quick_known + NULL`，绝不进 compute-batch。

## 7. 与「次日起复习」的适配

产品决策是**首评当天不进复习队列**；统一流程把正常答案先存为 pending，按计划批量结算，再写 FSRS 状态：

1. **answer 当场只记 pending**：普通 choice（`unknown/known`）应答时同一事务写一条 `study_attempts`（`choice/elapsed_ms/rating/stage`，`review_record_id=null`）并把计划项置 `showing_detail`；此时**不调 compute**、不写 `user_words`/`review_records`。`next` 只把当前详情项置 `done` 并推进，**永不触发 compute**。答前没有 `fsrs_state` 的 pending 是 `first_recall`，有 FSRS 状态的是 `review`。
2. **三个结算时机（一个 plan 一批）**：① 该 plan 全部项被 answer 接受（`answered_count == total_items`）时，使条件成立的最后一条 answer 在同一事务里对本 plan 全部 pending 调**一次** `POST /train/fsrs/compute-batch`（≤50 条）；全部已接受后立即结算，不等用户 next。秒了不进入批；若最后一条是秒了而前面有 pending，仍触发这些 pending 的批；无 pending（如全秒了）不调空批。② 只完成一部分时，srs 常驻**午夜结算器**在该 plan 时区 `(local_date + 1)::timestamp AT TIME ZONE timezone &lt;= now()` 且有 pending 时，逐 plan 调一次 compute-batch 结算已完成子批（含停在 detail 的已答项）；启动扫一遍、之后周期扫描，`enter` 遇到期旧 pending 先同步补结。③ 当日进度为 0（含全未答）不调用。结算不替用户 next、不把未答 `waiting_answer` 标 done、不强关旧计划。
3. **首评（`first_recall`）**：`stability</BT>/`difficulty` 传 null（没有旧状态），compute 按初始公式返回 S0/D0 与 `next_interval_days`；srs **忽略返回间隔**，`next_review_at` 恒置为**该 plan 的 `local_date/timezone` 的下一当地日 00:00**，即使到次日才结算也不顺延到结算日之后。成功写初始 `user_words`（`fsrs_state` 按 `NextState("",rating)`，`review_count +=1</BT>）与一条 `review_records</BT>（`state_before=null`、`stability_before/difficulty_before=null`）；`again/hard/good/easy` 四档都接受、都写记录，`again` 不是「跳过」。
4. **复习（`review`）**：送答前已有的 `stability/difficulty`，`elapsed_days = ElapsedDays(last_review_at, attempt.created_at, plan 时区)`。成功更新 `user_words`、写一条 `review_records`（`state_before` 非空）并回填 attempt 的 `review_record_id`；`again` 也走 compute 并写记录，`lapse_count++</BT>、`state_after = NextState(state, rating)`，**不回当天 queue 队尾**。成功后 `last_review_at = reviewed_at`；`next_review_at = ApplyInterval(reviewed_at, next_interval_days, plan 时区)`（`intervalDays &lt; 1` 落到 reviewed_at 当地次日 00:00，否则 reviewed_at 当地时间 00:00 + I 天）。新写恒 `hint_level=none`。
5. **`reviewed_at` 是原答案时刻**：批里每条 `reviewed_at = study_attempts.created_at`（UTC，用户第一次接受 answer 的服务器时刻），不是 midnight sweeper 或最后 answer 的结算时刻；`review_records.reviewed_at`、`last_review_at` 与 `elapsed_days` 都按它。这样晚结算不改写事实，也不把到期时刻往结算日漂。
6. **失败与整批**：compute-batch 非 2xx/超时/缺结果/顺序·`item_id` 不符/空 S·D → `503/90002`，该次结算事务全回滚、**不本地兜底算**。最后 answer 触发失败时该 answer 回滚（项仍 `waiting_answer`、`answered_count` 回退；之前已提交的 pending 保留），同 `operation_id` 重试；午夜失败留下 pending 下轮重试，`enter` 补结失败则不建当天新计划。仅 `instant` 不依赖 compute。
7. **秒了不是 FSRS**：`choice=instant` 不送 compute、不写 `review_records`、不改 FSRS 状态；写 `user_words.skipped_at=now` 并把当前 FSRS/掌握度/计数清成 skipped 形态（历史 records/attempts 不删），写 `stage=quick_known rating NULL` 的 attempt，计当天一项完成、同事务转 `showing_detail`。该词永久不再进入候选/复习。详见 [docs/design/26 §2.3/§2.4](../design/26-统一学习流程设计稿.md)。
8. 因上一次复习的 `last_review_at` 是原答日、`next_review_at` 是当地 00:00，常规到期词 `t≥1`；仍保留 5.4 的 `min()` 分支，防止同日补答/时钟异常造成 `t&lt;1` 时算出负数。

## 8. `compute-batch` 契约

`POST /train/fsrs/compute-batch`（服务间调用，完整字段与错误见 [02-api-contract.md](02-api-contract.md) §5.1.1；设计 [docs/design/26 §2.6](../design/26-统一学习流程设计稿.md)）。新 srs 只调这个批量入口，**一次 plan 一批**；旧 `POST /train/fsrs/compute` 只为旧调用方兼容保留，新 srs 不调用、更不得 N 次循环。

请求 `user_id` + `items[1..50]`，每项至少：

~~~json
{
  "user_id": "u_000001",
  "items": [
    {
      "item_id": "4f5d2b8e-06dc-4bc2-a3c0-0a3d7f6e9b11",
      "word_id": "w_00000042",
      "rating": "easy",
      "hint_level": "none",
      "stability": null,
      "difficulty": null,
      "elapsed_days": 0,
      "reviewed_at": "2026-12-19T03:20:15.123Z"
    }
  ]
}
~~~

- `item_id` 是调用方的不透明关联 id（srs 用 `study_attempts.operation_id`），批内唯一；结果同序回显。对同用户只加载一次参数与 `model_kind/params_version`，逐条按请求顺序走与单条 compute 完全相同的 FSRS 公式；`results` 与 `items` 同长度同顺序。
- 每项：`rating ∈ {again, hard, good, easy}` 严格字符串，`hint_level` 新写 `none`；`stability/difficulty` 为 null 表示首评（5.1 初始状态），旧词复习传已有状态；有 `stability` 必须给 `elapsed_days`；`reviewed_at` 是 attempt.created_at 的 UTC RFC3339（不是结算时间）。`item_id`/`choice`/`elapsed_ms` 等不属 train 的字段会被 `extra=forbid` 拒不接收。
- 响应 `data`：`{model_kind, params_version, results:[{item_id, next_interval_days, new_stability, new_difficulty, retrievability}]}`。`retrievability` 在 `stability=null`（首评）为 `null`，不要伪造成 1.0；首评 `next_interval_days` 也照算返回，srs 按第 7 节忽略并压到下一 plan 日 00:00。
- **整批原子拒绝**：空数组 / 超过 50 / 重复或空白 `item_id` / 非法 rating·hint / 数值 NaN·Inf / 给了 stability 无 elapsed_days / 任一 FSRS 输入错 → 整批 `400/10001`、`data:null`，**不返回任何部分 results**。参数不存在（表空）→ `500/90001`，不用硬编码兜底悄悄算；缺 token 401、scope 错 403。train 接口只读、不写任何表，失败后可安全重试同一批。
- **srs fail-closed**：compute-batch 非 2xx、超时、缺项/乱序·`item_id` 不符、空 `new_stability/new_difficulty` → `503/90002`，不在本地算，本次结算事务全回滚：不写 `user_words`/`review_records`、不回填 `review_record_id`。最后 answer 失败连该 answer 一起回滚，午夜失败留下 pending 重试；详见 [07](07-fsrs-architecture.md) §7 与 [docs/design/26 §2.4](../design/26-统一学习流程设计稿.md)。

## 9. 黄金用例（契约测试基线）

下面是按第 5 节公式算出的参考值，`desired_retention = 0.9`、`enable_fuzzing = false`。
compute 与 trainer 两侧的实现及测试都必须逐项对上（`S`、`D`、`I` 保留 4 位小数比对）。

**首评**

| 首评评分 | G | S0 | D0 |
|---|---|---|---|
| again（不认识 / 到点不认识） | 1 | 0.2120 | 6.4133 |
| hard（认识 5 秒后、未到点） | 2 | 1.2931 | 5.1122 |
| good（认识 2–&lt;5 秒） | 3 | 2.3065 | 2.1181 |
| easy（统一流程首评接受；也用于认识 &lt;2 秒/到点认识） | 4 | 8.2956 | 1.0000 |

**复习**（起始 `S=2.3065, D=2.1178`，即一个刚学会的词）

| 场景 | t（天） | 评分 | R | S' | D' | I |
|---|---|---|---|---|---|---|
| 到期复习 | 1 | good | 0.9468 | 7.3155 | 2.1109 | 7 |
| 到期复习 | 1 | again | 0.9468 | 0.5713 | 7.3944 | 1 |
| 到期复习 | 1 | hard | 0.9468 | 5.3189 | 4.7527 | 5 |
| 到期复习 | 1 | easy | 0.9468 | 11.6878 | 1.0000 | 12 |

**其它边界**

| 场景 | 起始 S | 起始 D | t | 评分 | R | S' | D' | I |
|---|---|---|---|---|---|---|---|---|
| 提前复习 | 10.0000 | 3.0000 | 2 | good | 0.9728 | 17.7671 | 2.9922 | 18 |
| 逾期复习 | 10.0000 | 3.0000 | 30 | good | 0.8094 | 68.0768 | 2.9922 | 68 |
| 长期词逾期 | 100.0000 | 2.5000 | 200 | good | 0.8459 | 434.9462 | 2.4927 | 435 |

`t = 0` 时 `R = 1.000000`（由 5.2 直接得出，用于防除零）。

> 这些数值由 py-fsrs 公式转写计算得出，**未经官方实现的机器校验**（当前环境无法安装 `fsrs` 包）。
> 等 train-service 落地后，应在 CI 里用官方 `fsrs` 库跑一遍同样用例做交叉验证，不一致以官方为准并同步改本文。

## 10. 参考

- [py-fsrs scheduler.py](https://github.com/open-spaced-repetition/py-fsrs/blob/main/fsrs/scheduler.py)（公式与默认权重来源）
- [ts-fsrs 文档](https://github.com/open-spaced-repetition/ts-fsrs)（TypeScript 实现，可作 Java 移植参照）
- [The Algorithm wiki](https://github.com/open-spaced-repetition/fsrs4anki/wiki/The-Algorithm)（模型推导）
