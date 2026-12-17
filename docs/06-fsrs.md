# 06 · FSRS 调度规格

> 本文是 `train-service.compute` 的唯一算法说明，也是 srs 与 train 的接口依据。
> 参数集见 [seeds/01_fsrs_params_universal.sql](../seeds/01_fsrs_params_universal.sql)，已灌入 `svc_train`。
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

## 6. 评分映射（v2 已确认决策）

| 来源 | 值 | 映射到 G |
|---|---|---|
| 新词首评（`first_recall`） | `again` | `1` again |
| | `hard` | `2` hard |
| | `good` | `3` good |
| 复习四档 | `again / hard / good / easy` | `1 / 2 / 3 / 4` |
| 提示通过（hint_level ≠ none 且答对） | — | 强制 `2` hard，且 `consecutive_correct_no_hint = 0` |
| 三级提示 / 未通过 | — | `1` again |

`G = 4`（easy）只可能来自旧词复习四档，新词首评不接受 `easy`。提示强度先收窄评分：`again` 恒为 `again`，`l3` 把非 again 收窄为 `again`，`l1/l2` 把 `good/easy` 收窄为 `hard`；落到 attempt 与 compute 的是收窄后的有效评分。新词先经过 `learn-complete`（无评分、不调 compute），其后的首评才开始 FSRS。旧 `unknown/vague/known` 自评和 `initial_self_eval` 已退役。

## 7. 与「次日起复习」的适配

产品决策是**首评当天不进复习队列**，FSRS 原版同一卡片当天可多次复习。v2 的适配：

1. **新词学习（`learn-complete`）**：不调 `compute`、不写 `user_words`/`review_records`，只把计划项送到队尾等待首评。
2. **首评（`first_recall`）**：`again` / `hard` / `good` 都调 `compute`（此时无旧状态，`stability`/`difficulty` 传 null），只用返回的初始 S/D；`next_review_at` 置为**用户本地时区的次日 00:00**，忽略 `next_interval_days`。三个评分都写初始 `user_words` 与一条 `state_before=null` 的 `review_records`；`again` 记为「没记住」并结束该项（`done_not_remembered`，不回队尾），`hard/good` 记入 `remembered_count`。
3. **复习**：`next_review_at = 用户本地「今日 00:00」+ I 天`。旧词 `again` 只在 v2 队尾重排，不调 compute、不改 `user_words`、不写 `review_records`；其他三档调 compute 并落库。

   不按 `reviewed_at + I 天` 算，是为了让到期时间落在固定的本地清晨：
   否则晚上复习会把后续所有到期时刻越推越晚，队列扫描出来的时间会逐渐漂到深夜。
4. 因为此后 `t ≥ 1`，5.4 里的 `S_short` 分支正常不会生效；实现仍保留 `min()`，防止补录或时钟异常导致 `t < 1` 时算出负数。

## 8. `compute` 契约

`POST /train/fsrs/compute`（服务间调用，见 [02-api-contract.md](02-api-contract.md) §5）

请求：

```json
{
  "user_id": "u_000001",
  "word_id": "w_00000042",
  "rating": "good",
  "hint_level": "none",
  "stability": 2.3065,
  "difficulty": 2.1178,
  "elapsed_days": 1,
  "reviewed_at": "2026-12-11T03:20:15.123Z"
}
```

- `stability` / `difficulty` 为 `null` 表示首评（5.1 初始状态）；旧词复习传已有状态。
- `hint_level ∈ {none, l1, l2, l3}`，SRS 已按 §6 收窄 rating，仍把原始 hint 传入供留痕。

响应 `data`：

```json
{
  "next_interval_days": 7,
  "new_stability": 7.3155,
  "new_difficulty": 2.1109,
  "retrievability": 0.9468
}
```

- 首评时 `next_interval_days` 也照算返回，但 srs 按第 7 节忽略它。
- 首评时 `retrievability` 返回 `null`——还没有"上次复习"，保留率无从谈起，不要伪造成 `1.0`。
- 参数不存在（表空）→ `500 / 90001`，**不要**用硬编码兜底悄悄算。
- `compute` 整体不可用或返回空 `new_stability`/`new_difficulty` → **srs fail-closed，不在本地算**：本次不写 `user_words`/`review_records`/attempt，不改变计划项与记住数，返回 `503/90002`；客户端用同一个 `operation_id` 重试。不把降级提交记为成功，也不写空 S/D。`learn-complete` 与旧词 `again` 不依赖 compute，照常成功。详见 [07](07-fsrs-architecture.md) §7。

## 9. 黄金用例（契约测试基线）

下面是按第 5 节公式算出的参考值，`desired_retention = 0.9`、`enable_fuzzing = false`。
compute 与 trainer 两侧的实现及测试都必须逐项对上（`S`、`D`、`I` 保留 4 位小数比对）。

**首评**

| 首评评分 | G | S0 | D0 |
|---|---|---|---|
| again（旧自评 unknown） | 1 | 0.2120 | 6.4133 |
| hard（旧自评 vague） | 2 | 1.2931 | 5.1122 |
| good（旧自评 known） | 3 | 2.3065 | 2.1181 |
| easy（v2 首评不接受；仅公式保留） | 4 | 8.2956 | 1.0000 |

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
