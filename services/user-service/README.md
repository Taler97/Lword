# user-service

账号体系与全局设置。是全系统唯一颁发 token 的地方。

## 技术栈

**待定。** 由本服务负责人选型，定下来写在这里：语言与框架、DB 访问层、迁移工具。

## 职责
- 注册 / 登录 / token 签发与验签
- 用户全局设置（每日新词量、辨析自动弹出、提示开关、当前词书）
- FSRS 模型状态展示（通用 / 专属、训练进度）
- 内部接口：其他服务验 token、取用户设置

## 不做
- 不存任何业务数据（学习记录、阅读记录在对应业务服务）
- 不实现 FSRS 计算

## 目录索引（当前状态）

本服务尚未进入功能开发，仓库里目前只有本 README。落地时按下面的结构建目录，并**在这里逐项写清每个文件的职责**（模板可参考 `services/srs-service/README.md` 的「目录索引」）：

| 路径 | 职责（规划） |
|---|---|
| `app/main.py` | 应用入口：lifespan、异常→统一信封、`/healthz`·`/readyz` |
| `app/api.py` | 路由：注册/登录/`/me`、settings 读写、`internal/auth/verify` |
| `app/service.py` | 账号编排：密码哈希、token 签发/验签、设置合并（缺省值） |
| `app/repo.py` | 参数化 SQL（`users`、`user_settings`） |
| `app/domain/` | 纯函数：token 编解码、设置校验（每日新词 5–50 等） |
| `tests/` | 登录/验签回环、设置边界、重复注册的单测 + 真库集成 |

**约束**：全系统只有这里签发 token；其他服务不得各自实现验签逻辑（只调 `internal/auth/verify`）。

## 接口
见 [docs/02-api-contract.md](../../docs/02-api-contract.md) 第 2 节。前缀 `/users`。

## 自有库
`svc_user`：`users`、`user_settings`。详见 [docs/03-db-schema.md](../../docs/03-db-schema.md) 第 1 节。

## P0 交付
- 注册、登录、`/me`
- settings 读写
- `internal/auth/verify` 内部验签
