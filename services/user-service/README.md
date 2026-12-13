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

## 接口
见 [docs/02-api-contract.md](../../docs/02-api-contract.md) 第 2 节。前缀 `/users`。

## 自有库
`svc_user`：`users`、`user_settings`。详见 [docs/03-db-schema.md](../../docs/03-db-schema.md) 第 1 节。

## P0 交付
- 注册、登录、`/me`
- settings 读写
- `internal/auth/verify` 内部验签
