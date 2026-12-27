# trainer · 离线 FSRS-6 训练器

> 依据：[docs/core/07-fsrs-architecture.md](../../docs/core/07-fsrs-architecture.md)。本文只描述离线训练器，不改变 `train-service` 的 compute 路径。

独立 Python 包（`retain-fsrs-trainer`），在 GPU/开发机上离线运行：

```text
GET  /srs/internal/reviews/export   → 导出用户的复习序列
       ↓  build_dataset / chronological split
     train_dataset（PyTorch 可微 FSRS-6）
       ↓  model.json（21 个候选权重 + 评估/追溯字段）
POST /train/internal/models/import  → 可选，只入库为未启用候选
```

- **不连数据库**、不读取 `svc_train`/`svc_srs`，不调用任何 compute 路由，也不自动切换模型。
- 只对外发两类请求：SRS 内部导出（`srs:reviews:export`）与 train-service 模型导入（`train:model:import`），都用 auth-service 签发的 service token Bearer。
- 不引入常驻 HTTP 服务；一次 CLI 进程完成“取数 → 训练 → 落盘 → 可选导入”。

## 目录

| 路径 | 职责 |
|---|---|
| `fsrs_trainer/spec.py` | 权重上下界、评分映射、默认权重与 `validate_weights`；当前 compute 不读 w19，训练固定 w19 为默认且不更新 |
| `fsrs_trainer/torch_fsrs.py` | 与 `train-service/app/fsrs.py` 对齐的可微 FSRS-6 公式（R/S/D 及其下一步） |
| `fsrs_trainer/data.py` | 按词整理从 `state_before=null` 开始的完整历史链；坏链整段跳过并计数 |
| `fsrs_trainer/train.py` | 按事件时间切分、padding、batched 递推、Adam 拟合、holdout 和 baseline 的 RMSE |
| `fsrs_trainer/export.py` | SRS 导出分页客户端（校验 `page`/`total` 稳定）与 train-service import 客户端 |
| `fsrs_trainer/synthetic.py` | 仅用于开发机验证的合成复习导出（**不是真实数据**） |
| `fsrs_trainer/cli.py` | `fsrs-trainer fetch` / `fsrs-trainer train` |
| `tests/` | 标量公式一致性、数据链、导出分页/import、切分与合成训练测试 |

## 安装

要求 Python 3.11+；训练依赖 PyTorch，CLI/导出依赖 httpx。

```powershell
python -m pip install -e "services/trainer[dev]"
python -m pytest services/trainer
```

Windows 开发机若有 NVIDIA GPU，建议安装官方 CUDA wheel（例如 `--index-url https://download.pytorch.org/whl/cu128` 的 `torch`），然后用 `--device auto`；无 CUDA 时自动回退 CPU。`--device cuda` 请求不可用的 CUDA 会直接报错而不是静默回退。

## 使用

`FSRS_TRAINER_TOKEN` 是外部 service token，只从环境变量或 `--token` 读，不写进文件/日志。`--token` 会留在 shell 历史，建议用环境变量。

```powershell
# 1) 只读导出：user_id 是 SRS 的数值用户 id；since 闭区间、必填
$env:FSRS_TRAINER_TOKEN = "<service token>"
fsrs-trainer fetch `
  --reviews-url http://127.0.0.1:8003/srs/internal/reviews/export `
  --user-id 7 --since 2026-01-01T00:00:00Z `
  --out review-export.json

# 2) 本地训练：--user-id 写进 model.json，应是 train-service 接受的 u_ 字符串 id
fsrs-trainer train --input review-export.json --user-id u_000007 `
  --output model.json --device auto

# 3) 可选：导入为候选；仍然不会启用
fsrs-trainer train --input review-export.json --user-id u_000007 `
  --output model.json --device auto `
  --import-url http://127.0.0.1:8005/train/internal/models/import
```

- `fetch` 按 1-based 页码拉完 `total`；中途 `total` 变化或页为空会报错，不拼接两个快照。默认 `page_size=1000`。它写出 `{user_id,since,until,records,total}`（`total` 与收回记录数一致）。
- `train` 输出契约字段完整的 `model.json`，原子替换到 `--output`；stdout 只有一行摘要 JSON（不回显权重/token），进度写到 stderr。`--quiet` 关闭常规 stderr 诊断（错误和跳过记录警告仍输出）。
- 可选 import 成功后 CLI 会验证响应 `is_active is false`；`holdout_rmse > baseline_rmse` 时生成本地模型但打印警告，import 仍成功入库，是否可启用由 train-service 的 `switchable` / `model/switch` 决定。
- `train --user-id` 原样写入 `model.json`，推荐用契约示例格式 `u_000007`；不要把它和 `fetch --user-id` 的 SRS 内部数值 id 混淆。

## 数据集与切分

- 输入逐条为 SRS export 白名单记录：`word_id`、`rating`（`again/hard/good/easy`）、`reviewed_at`、`state_before`、`elapsed_days` 等。客户端/文件里带更宽的导出包装也接受。
- 按 `word_id` 分组、按 `(reviewed_at, 原始索引)` 排序。只有 `state_before is null` 才开启一条 chain；早于第一个首评、或历史中间没有首评的记录会被跳过。
- 首评不计 loss（只需初始化 S/D）。非首评缺 `elapsed_days`、不是数、小于 1 或为 bool 时，**当前整条 chain 及该事件**丢弃并计入 `skipped_records`；之后的新首评可重新起链。
- 合法的非首评才参与监督：label 为 `rating != again`。预测在每条 chain 上用**实际历史评分**更新 S/D（与 compute 一致）。
- 所有合法的非首评事件按事件时间排序，末尾 `round(total * holdout_fraction)`（至少 1 条、至少留 1 条训练）作为 holdout，**绝不随机打乱**。`baseline_rmse` 用 FSRS-6 默认权重；`holdout_rmse` 是训练后 best checkpoint 的预测 RMSE。

## 优化目标与护栏

- 全批量 Adam + 余弦学习率衰减；优化 train 部分的事件二分类交叉熵（label = 非 again），每轮后用 train 的 BCE 选 best checkpoint（不是用 holdout 选），`patience` 不改善提前停。初始候选就是默认权重；若始终没改善则保留默认权重。
- 每次优化 step 后把权重夹到 `LOWER`/`UPPER`，并把 `w19` 恢复为默认且向量梯度置 0（当前 compute 不读取 w19）。输出前再跑 `validate_weights` 防止越界/长度错。
- `--epochs` 默认 200、`--learning-rate` 0.03、`--patience` 50、`--seed` 0、`--holdout-fraction` 0.2。数据不足（无首评链或无合法非首评）会失败退出，不生成模型。
- 训练是离线拟合：不打印权重或 token；模型字段、data_until（UTC 毫秒 Z）、trained_at、git_sha 用于 train-service 侧追溯。

## 开发机合成验证

`synthetic.py` 用固定真权重模拟 FSRS-6 生成的复习（默认 64 词、8–24 次、带固定 seed）。只验证训练闭环，不代表线上模型质量；在 `.local/` 下保存合成输入和产物，禁止提交。

```powershell
python -c "import json; from pathlib import Path; from fsrs_trainer.synthetic import make_synthetic_export; Path('.local').mkdir(exist_ok=True); Path('.local/synthetic-export.json').write_text(json.dumps(make_synthetic_export(), ensure_ascii=False), encoding='utf-8')"
fsrs-trainer train --input .local/synthetic-export.json --user-id u_synthetic `
  --output .local/model.json --device auto
```

验证报告（本地合成数据，非生产数据）见 [docs/core/05-progress.md](../../docs/core/05-progress.md) 最新 trainer 条目。

2026-12-24 开发机实测（Windows / Python 3.12 / torch 2.11.0+cu128 / RTX 4060 Laptop）：

- `python -m pytest services/trainer -o addopts="" -q` → `30 passed in 7.64s`；包含 12 个标量/可微公式 parity 用例、合成训练的 holdout 改善、CLI 与导入响应。
- 固定 seed 20261224 的合成导出：64 词 / 1004 条记录 / 940 个 loss 事件 / 1351 天 / 0 条跳过。mock 导出 HTTP `page_size=37` 分页共 28 页，fetch 与源记录逐条一致；GPU `cuda` 训练默认 200 epochs 用时 29.28 s，752 条 train 事件 / 188 条 holdout 事件；holdout RMSE 0.000634，baseline RMSE 0.008184（仅此合成样本）。
- 对本地 mock import 接口发送候选模型，响应 `is_active=false`，收到的 payload 与 model.json 一致；抓取的 stdout/stderr 中不含 service token。产物在 gitignored `.local/trainer-validation/`（含 `validation-result.json`），未入库。
- 这是从同一合成生成器产生的数据，不能作为真实用户模型质量或生产接口联调的证据；未连接真实 SRS / train-service，也未部署。

## 已知边界

- 这不是用户调度器：没有选用户、定时器、自动 import/switch 或 model registry；这些仍留给后续实现。
- **需评审的实现偏差**：docs/core/07 §1 写的是“FSRS 公式只有一份实现（共享 core/）”。当前仓库不存在 `core/`，且 train-service 明确不能装 PyTorch。本实现把 `train-service/app/fsrs.py` 作为运行时标量源，trainer 另写 `torch_fsrs.py` 可微镜像，用常量检查与逐步 parity test 防漂移；这仍然是两份公式，需 owner 决定接受此护栏，或先补共享 core 后再合。
- 训练公式是对 `train-service/app/fsrs.py` 的可微镜像，必须有 `tests/test_torch_parity.py` 作为漂移防线；修改运行时公式、常量或 21 权重边界时必须同步并重跑该测试。
- 真实数据 export 必须用 auth-service 换到合适 scope 的 service token；开发机没有这些凭证时只能做合成/模拟 HTTP 验证。
