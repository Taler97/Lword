# train-service

FSRS 参数管理与间隔计算。P0 只是一个**纯计算服务**；训练（P2）是**离线程序 trainer**，跑在 GPU 机，不在本服务进程内。
架构决策见 [docs/07-fsrs-architecture.md](../../docs/07-fsrs-architecture.md)，公式与黄金用例见 [docs/06-fsrs.md](../../docs/06-fsrs.md)。

## 技术栈

**Python**（已定，2026-12-11）。

- 与离线 `trainer` 同语言——二者共享同一份 FSRS 公式实现，换语言等于公式写两遍（见 [07](../../docs/07-fsrs-architecture.md) §1）
- `compute` 是纯算术，**不依赖 PyTorch**；torch 只出现在离线 trainer 侧
- 部署在 B 机，与 srs 同机回环

## 职责

- 提供 `compute`：给定稳定度、难度、间隔、评分，返回新状态与下次间隔（纯函数，无状态）
- 从 `fsrs_params_universal` / `user_fsrs_models` 读参数，按用户选生效版本（专属 → 通用）
- 接收离线 trainer 产出的 `model.json`（`POST /internal/models/import`），存为候选
- 模型启用 / 回退（`POST /fsrs/model/switch`）
- 数据准备度计算（复习记录数、覆盖词数、跨度、评分多样性）

## 不做

- **绝对不能**写学习记录或复习记录（只读 srs 的数据）
- **不在本服务里跑训练**：训练是分钟级 PyTorch 批处理，B 机内存装不下，会挤垮 compute
- 不接触词条、不接触文章
- 不实现"训练"这套计算：本服务只做**导入 + 启用 + 推理**

## 接口

见 [docs/02-api-contract.md](../../docs/02-api-contract.md) 第 5 节。前缀 `/train`。

## 自有库

`svc_train`：`fsrs_params_universal`（P0）、`training_tasks`（P2）、`user_fsrs_models`（P2）。

**本服务是 `svc_train` 的唯一写者**——trainer 不连库，只能通过 `POST /internal/models/import` 上报。

## P0 交付

- 参数**从表读**（[seeds/01](../../seeds/01_fsrs_params_universal.sql) 已灌入 FSRS-6 冷参数），**不要写进代码**
- `fsrs/params` 返回当前通用参数集
- `fsrs/compute` 按 06 的公式实现**真实 FSRS-6**（不是"简化逻辑"），并用 06 §9 的黄金用例做单测
- 不可用时的语义：**srs 降级，不在本地兜底计算**（见 07 §7）
