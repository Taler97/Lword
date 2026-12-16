# user-service v2 对齐重写设计稿

> 状态：**草案，待评审**。本 PR 只落设计稿并登记进度，不改代码、DDL、migration、seed 或部署脚本。
>
> 依据：[服务重写设计稿模板](../../../docs/_模板-服务重写设计稿.md)、[API 契约](../../../docs/02-api-contract.md)、[身份与表设计](../../../docs/03-db-schema.md)、[v2 跨库改造](../../../docs/15-v2-跨库改造.md)、[数据装载决策](../../../docs/16-数据装载决策.md)、[技术栈选定](../../../技术栈选定.md)、[auth-service 设计](../../auth-service/design/独立鉴权服务详细设计.md)与 [auth-service API](../../auth-service/API.md)。文中的新字段、错误码和执行步骤均是**评审提案**；当前 `docs/02` 仍是契约权威。
>
> **范围边界**：本稿只设计 user-service 的 v2 Go 重写与到 auth-service、srs-service 的接入边界。账号表迁移、`/auth/*` 的登录实现、SRS 的调用代码修改都不在本 PR；它们是上线前置条件或后续独立 PR。

## 0. 元信息

| 项 | 值 |
|---|---|
| 主题 | user-service v2 对齐的 Go 重写 |
| 作者 | lead |
| 日期 | 2026-12-16 |
| 服务 | user-service（接口边界涉及 auth-service、srs-service；前端通过用户设置接口接入） |
| 依据 | 上列文档、当前 `services/user-service` Python 实现、已验证的 SRS Go 客户端 |
| 状态 | 草案，待评审 |
| 现有事实 | 现为 Python 过渡实现；`docs/05-progress.md` 记录 16 个单测（含 1 个真库）。技术栈已定为 Go，重写未开始；代码仍使用 `current_book_id`，且认证仍由本服务签发 HS256 token。 |

## RFC 摘要

1. **要解决什么问题**：user-service 仍保留已决定退役的注册/登录、密码和 token 签发；接受 `X-User-Id`、`X-Service` 及可选内部 token；设置仍读写 v2 已废弃的 `current_book_id`，新认证用户首次读取也不能懒建设置行。SRS v2 已经按 `PUT /users/me/settings {"current_book_uid": ...}` + 内部读回接入，现状直接阻塞选书联调。
2. **方案**：用 Go（chi + pgx，沿用仓库已定栈）重写为只负责设置/模型状态读写与健康检查的服务。用户 token 只由 auth-service 签发的 EdDSA JWT，本地经 JWKS 验签并从数字 `sub` 取 `user_id`；内部读接口只接受带 `users:settings:read` 的 service token。设置以 `current_book_uid` 为唯一当前书字段；行缺失时按 `user_id` 幂等懒建默认行。不再在 user-service 实现任何账号、密码或 token 签发。
3. **影响面**：`svc_user.user_settings.user_id → svc_user.users.id` 的旧外键必须先经独立批准移除，否则新认证用户不能懒建行；旧 `current_book_id` 需审计后停止读写并另行清理；旧注册/登录/me/内部 verify 路径退役并切到 auth-service；SRS 默认端口/URL 配置有错项，要在联调 PR 修正；前后端需改字段和鉴权方式。不需要新增表，不跨库查询。
4. **回滚**：本设计 PR 直接 revert。实现阶段不做 Python/Go 双写。执行 DDL 前先做可恢复快照；回滚优先回上一个 Go 版本或快照，账号迁移和 auth token 生效后旧 Python 不能仅靠切回进程恢复（它不认 EdDSA token，也不写新列）。
5. **验收**：四个设置/模型接口的字段、负例、懒建并发、旧数据保留与 UTC 毫秒格式有自动测试；真实 auth-service token 与真实 PostgreSQL 通过；SRS 用真实用户 token 调 PUT、再用 service token 读回能看到新 `current_book_uid`；旧 Python 退役路径、旧列和文档清理可核对。

## 1. 背景与旧实现盘点

- **旧实现**：`services/user-service/app` 下 10 个 Python 文件、约 487 行；`services/user-service/tests` 5 个文件、约 241 行。入口与路由见 `app/main.py`、`app/api.py`，设置模型见 `app/schemas.py`，SQL 见 `app/repo.py`。[服务 README](../README.md) 与 [docs/05](../../../docs/05-progress.md) 提供现状入口。
- **旧接口共 8 个操作**：`/users/auth/register`、`/users/auth/login`、`GET /users/me`、`GET|PUT /users/me/settings`、`GET /users/me/fsrs-model-status`、`POST /users/internal/auth/verify`、`GET /users/internal/settings/{user_id}`。其中注册、登录、me、内部 verify 属于应迁往 auth-service 的职责。
- **旧认证不安全且已被新契约废止**：`app/config.py:33-39` 有 `USER_JWT_SECRET`（有开发默认值）、168 小时 HS256 token、`USER_INTERNAL_TOKEN`、`USER_INSECURE_DEV_AUTH`；旧用户路由可从 `X-User-Id` 取身份，内部路由只要求 `X-Service`、可选内部 token。新契约明确 `auth-service` 是账号和 token 唯一权威；这些旁路不能带入 Go 实现。
- **设置与 v2 不一致**：`app/schemas.py` 与 `app/repo.py` 的允许列是 `daily_new_words`、`current_book_id`、`auto_popup_discern`、`hint_enabled`、`fsrs_model_kind`；`docs/15-v2-跨库改造.md:52-81` 已把当前书改为字符串 `current_book_uid`，旧 bigint 列只应过渡。`app/service.py` 的 `fsrs_model_status` 仍是 P2 占位 `{model_kind, training:{status:"not_started",params_version:null}}`，未连接训练服务。
- **懒建与 404 不一致**：旧 GET 设置、内部读设置遇到没有行时返回 404 `40002`；目标契约 [docs/02 §2.2](../../../docs/02-api-contract.md) 要求按 access token 的 `sub` 定位用户，并在首次读写时按 `user_id` 懒建默认行。新用户经 auth-service 注册后不会自动获得 user_settings 行，旧行为会让第一次 GET 直接 404。
- **数据库现实与目标文档有缺口**：`db/baseline/01-svc_user.sql:53-65` 仍同时有 `current_book_id`、`current_book_uid`；`:231-235` 的 `user_settings_user_id_fkey` 仍引用旧 `users(id)`。按 [docs/03](../../../docs/03-db-schema.md)，目标 `user_settings.user_id` 只保存跨库引用值、不建 FK。这个实际约束阻止为 auth-service 新账号创建设置行，不能假装已经移除。
- **当前调用方**：SRS Go 客户端 `services/srs-service/internal/clients/clients.go:134-162` 已调用 `GET /users/internal/settings/{user_id}` 与 `PUT /users/me/settings`。其 `PUT` 使用用户原始 access token，发送 `{"current_book_uid": "<book_uid>"}`，随后内部读回并核对。除该客户端外，仓内没有找到别的可执行调用方；前端设置页目前仍按 [docs/09](../../../docs/09-前端接口冻结清单.md) 的说明临时从 SRS 今日包读取有效新词数。
- **为什么必须重写**：同时存在安全边界错误、职责已迁走、当前书列/响应字段错误和懒建缺失四项，不再是加一两个路由能修好的情况；技术栈已选 Go，本稿按服务整体重写处理。
- **旧实现处置**：设计合并后旧 Python 冻结，只修阻断联调的 bug，不新增旧表功能、不双写。新 Go 入口接管后不能再让 Python 接写同一库；等真实联调和切换验收完成再删除旧实现和旧引用。

## 2. 目标与非目标

**目标**

- 用 Go 实现四个 v2 设置/模型接口：用户 `GET|PUT /users/me/settings`、`GET /users/me/fsrs-model-status`，内部 `GET /users/internal/settings/{user_id}`；保留统一响应信封，并新增根健康检查。
- 用户路由只信 auth-service 签发的用户 access token；内部路由只信带 `users:settings:read` 的 service token；全部接受本地 JWKS 验签，不逐请求查用户库或 auth 库。
- 唯一用户标识来自验签后的正整数数字 `sub`；设置中的当前书只读写 `current_book_uid`。首次读或写时按 `user_id` 幂等懒建默认行。
- 保持原业务默认值、更新字段和 P2 占位语义；删除旧账务/认证/弱内部鉴权路径；测试覆盖真实 PostgreSQL、真实 auth-service 签发 token 与 SRS 联调。

**非目标（本次不做）**

- 不重做注册、登录、刷新、登出、改密、`/auth/me`、账号资料或邮箱验证；这些由 auth-service 负责，user-service 不保留代理路由。
- 不实现 FSRS 计算、个性化训练、上传权重或训练任务查询；`fsrs-model-status` 继续返回 P2 占位。
- 不新增时区列：旧表没有 timezone，`docs/08` 决定由 SRS 使用 `X-User-TZ` 处理时区，不能顺手加列。
- 不存储学习记录、词条、词书成员或生词本；不跨库 SQL/JOIN；不调用 SRS 来验证 `book_uid` 是否存在，存在性与候选书由 SRS 负责，user-service 只保存调用方提交的 UID。
- 不在本设计 PR 写任何代码、DDL、migration、seed、OpenAPI 或部署脚本；不改变 `svc_user.users` 的归属和删除时机。

## 3. 方案

### 3.1 目标技术栈与结构

- **语言与依赖**：Go + chi + pgx，采用 [技术栈选定](../../../技术栈选定.md) 已定的栈；sqlc/goose 是已选迁移工具，何时生成/接入由实现切片决定。JWT/JWKS 使用标准库 `crypto/ed25519`、`crypto/sha256`、`encoding/json` 与现有 auth 契约校验，不引入新的第三方 JWT 库；若实现需要其他新依赖，先另行取得同意。
- **目录提案**：`cmd/userd/main.go` 只做配置/装配和信号退出；`internal/config` 读环境变量；`internal/auth` 做 JWKS 缓存、EdDSA 用户 token/service token 校验；`internal/httpapi` 放路由、DTO、错误信封；`internal/service` 放用例；`internal/repo` 放 pgx 查询。纯校验/格式转换不应依赖 HTTP 或数据库，便于单测。

```text
services/user-service/
  cmd/userd/main.go
  internal/config/
  internal/auth/
  internal/httpapi/
  internal/service/
  internal/repo/
  go.mod
```

- **配置（名称提案）**：`USER_DATABASE_URL`（必填，只通过环境注入）；`USER_AUTH_JWKS_URL`（必填，指向 auth-service 的 `/auth/.well-known/jwks.json`，裸 JWKS）；`USER_LISTEN_ADDR`（默认 `:8002`，保留旧端口）；`USER_AUTH_ISSUER`（默认 `auth-service`）、`USER_AUTH_AUDIENCE`（默认 `retain-the-word`）。测试专用 `USER_TEST_DATABASE_URL` 只读测试配置。生产不提供默认数据库或签名密钥。
- **删除的旧配置**：`USER_JWT_SECRET`、`USER_TOKEN_TTL_HOURS`、`USER_INTERNAL_TOKEN`、`USER_INSECURE_DEV_AUTH`、`USER_DEFAULT_DAILY_NEW_WORDS` 都不进入新实现；默认每日新词数由表默认值/初始插入值决定（20），不再用可漂移的进程默认覆盖。日志级别可继续用运行配置，但不是接口契约。
- **端口/地址统一**：auth-service 已部署在 8001，user-service 保留 8002，SRS 使用 8003。当前 SRS Go 默认把 `SRS_LISTEN_ADDR` 设为 `:8002`（与 user 冲突），且 `SRS_USER_SERVICE_URL` 默认 `http://user-service:8001`（指到了 auth）；这两个 SRS 默认值需在 SRS 联调修复 PR/部署配置中改掉。本设计不修改 SRS 代码，也不把内网主机名写进仓库。
- **迁移与部署**：DDL 走仓库 `db/migrations` + `db/baseline`，不在启动时自动改库。user-service 尚未部署；实现通过真实库和 auth 集成后可一次性上线，先备份，再只保留 Go 一个写入者。

**鉴权与错误约定（按 auth 契约细化）**

- JWKS：`GET /auth/.well-known/jwks.json` 是裸 JWKS，不套 data 信封。实现按响应 `max-age`（契约默认 5 分钟）缓存公钥；遇未知 `kid` 只触发一次受并发合并限流的刷新，刷新失败时保留尚未过期的已缓存键，不把任意未验签 token 放行。
- 用户 token：仅接受 `alg=EdDSA`，校验 `kid` 能对应 Ed25519 公钥，并检查 `iss=auth-service`、`aud=retain-the-word`、必填 `exp`/`iat`、`token_use=user`、`sub`、`uid`、`sid`。`sub` 必须能解析为十进制正整数，才是 `user_id`；不得从请求体、路径或 `X-User-Id` 取用户。`uid` 是账号展示 UID，不作为 user_id。
- service token：同样验签和校验 iss/aud/exp/iat，必须有 `token_use=service` 与 `scope` 中包含 `users:settings:read`；`sub=svc:<client_id>` 不能当作用户 id。内部路由从路径取正整数 `user_id`。
- 错误：缺 token、签名/格式/iss/aud/kid/`sub` 非法 → 401 `20001`；过期 → 401 `20002`；token_use 或用错 scope/角色 → 403 `30001`；参数/JSON 类型或值非法 → 400 `10001`。服务内 DB/未知错误 → 500 `90001` 且只返回 request id，不泄 SQL/DSN；DB/JWKS 依赖不可用建议 503 `90002`。所有错误保留 `{code,message,data}` 信封，`data` 为 `null` 或协议约定值。
- **旧旁路全部删除**：不读 `X-User-Id`、`X-Service`、`X-Internal-Token`、不启用开发态免验签，不接受 HS256/none，不在本服务签发/刷新/解码 refresh token。本地验签没有逐请求 introspect；被禁用或登出的旧 access token 最多残留到其 `exp`（auth 的 access 有效期 15 分钟），这是已接受的边界，若要即时失效需另议 auth introspect。

### 3.2 旧 → 新对照表

| 维度 | 旧实现 | 新实现（提案） | 备注 |
|---|---|---|---|
| 代码/框架 | `services/user-service/app/*.py`，FastAPI + asyncpg | Go 入口 `cmd/userd` + `internal/{config,auth,httpapi,service,repo}`，chi + pgx | 旧 Python 设计合并后冻结、切换稳定后删除 |
| 表/列 | `svc_user.users` 和 `user_settings`；设置含 `current_book_id` | 只读写 `svc_user.user_settings`；用户设置以 `current_book_uid` 为当前书 | `users` 归 auth migration；旧列/外键需独立批准后清 |
| 用户定位 | HS256 的 sub 或 `X-User-Id`；账号 token 自签 | auth-service EdDSA access token 的验签后数字 `sub` | user-service 不再存密码、不签 token |
| 用户设置 | `/users/me/settings` GET/PUT，缺失 404 | 同路径 GET/PUT；首次读写懒建默认行；去 `current_book_id`，加 `current_book_uid` | 请求与响应为破坏性字段调整 |
| 模型状态 | `/users/me/fsrs-model-status`，`training` 是占位 | 同路径同占位；缺失设置行也先懒建 | 不在本期接训练任务 |
| 内部读取 | `X-Service`（及可选 `X-Internal-Token`） | Bearer service token + `users:settings:read` | 无旧头凭证 |
| 注册/登录/me/verify | user-service 的 4 条认证相关旧路由 | 迁往 auth-service；user-service 不再提供 | 见矩阵 |
| 配置 | `USER_JWT_SECRET` 等 8 项旧环境 | DB、JWKS、监听、issuer/audience 等显式配置 | 密钥不进仓库/日志 |
| 测试 | 16 个 Python 用例含 fake/旧 HS256 路径 | Go 单测/真 PostgreSQL/真实 auth-service token/SRS 联调 | 见 3.7 |

### 3.3 接口兼容矩阵

所有 user-service 路由带全局 `/users` 前缀；`/users` 由服务自身提供（不是 auth 的 `/auth`）。以下是**合入后拟同步到 docs/02 的提案**。

| 旧接口 | 新接口/去向 | 请求/响应差异 | 是否破坏兼容 | 调用方/前端影响 |
|---|---|---|---|---|
| `POST /users/auth/register` | `POST /auth/register`（auth-service，已存在） | 账号创建由 auth 负责；user-service 不再建 `users`+`user_settings` 两行，设置改懒建 | 是（路径/职责迁移） | 注册页改走 auth；首次设置读自动得默认值 |
| `POST /users/auth/login` | `POST /auth/login`（auth-service） | 返回 access+refresh token 对，不再是旧 `token/expires_in/user` 形态；详见 auth API | 是 | 前端客户端整体换 token 处理；user-service 不代理 |
| `GET /users/me` | `GET /auth/me`（auth-service） | 账号资料由 auth 返回；user-service 的 me 退役 | 是 | 账号页改调 auth；不在这里拼资料 |
| `POST /users/internal/auth/verify` | 退役；服务用 auth JWKS 本地验签 | 不再存在 POST verify 内部调用；返回 404 而非 200/401 | 是 | 旧内部调用方必须删；SRS 已按 JWKS |
| `GET /users/me/settings` | 同路径 | 鉴权改 EdDSA；响应删 `current_book_id`、加 `current_book_uid`；缺行不再 404，懒建后返回默认 | 是（字段/鉴权/404） | 前端设置页按新响应；SRS 已按新字段读 |
| `PUT /users/me/settings` | 同路径 | 鉴权改 EdDSA；可更新五字段不变；`current_book_id` 不再是字段，改 `current_book_uid`；其他见 3.4 严格校验 | 是（字段/鉴权） | SRS 的选书已发送新字段；旧前端必须换字段 |
| `GET /users/me/fsrs-model-status` | 同路径 | 鉴权改 EdDSA；缺设置行不再 404；`model_kind` 和 `training` 占位结构不变 | 部分（缺失行行为） | 前端可首次直接读；模型显示逻辑不变 |
| `GET /users/internal/settings/{user_id}` | 同路径 | 改用 service token+scope；缺行不再 404，懒建后返回完整设置；响应删 `current_book_id`、加 `current_book_uid` | 是（鉴权/字段/404） | SRS 内部客户端已用 service token 与新字段 |
| 旧 `/users/healthz`（运维用） | 根 `GET /healthz`、`GET /readyz` | 存活不查库；ready 做 DB `SELECT 1`，失败 503 `90002` | 运维路径变化 | 不属于 docs/02 业务接口；部署检查更新即可，可保留兼容别名待评审 |

**设置响应（GET、PUT 成功、内部 GET 共用同一 data）**：

```json
{
  "code": 0,
  "message": "ok",
  "data": {
    "daily_new_words": 20,
    "current_book_uid": "b_cet4",
    "auto_popup_discern": true,
    "hint_enabled": true,
    "fsrs_model_kind": "universal",
    "updated_at": "2026-12-16T08:00:00.000Z"
  }
}
```

- `PUT` 请求是原样 JSON 对象（不是信封），例如 `{"daily_new_words":25,"current_book_uid":"b_cet4"}`。允许字段仅 `daily_new_words`（整数 5–50）、`current_book_uid`（非空字符串，最多 32 个字符，与 `varchar(32)` 一致，或 `null`）、`auto_popup_discern`（bool）、`hint_enabled`（bool）、`fsrs_model_kind`（`universal`|`personalized`）。不发送额外 user id。
- 缺省字段保持原值，空对象 `{}` 成功并返回当前设置；上表每个成功响应都是完整设置对象。**提议**显式 `null` 只允许用于 `current_book_uid`（清空当前书），其余字段 null、类型不对、越界、未知键（尤其旧 `current_book_id`）一律 400 `10001`；严格校验是有意让旧客户端早失败。前端仍在冻结清单中，因此空值/严格校验的最终口径列入 §7 评审。
- `current_book_uid` 只校验类型/长度，不查 SRS、不确认书存在；候选书存在性由 SRS 选书入口负责，选书后 SRS 可读回核对。空字符串非法，不能拿空串冒充 null。
- `GET /users/me/fsrs-model-status` 的 data 保持旧形状：`{"model_kind":"universal","training":{"status":"not_started","params_version":null}}`，从设置行取 `fsrs_model_kind`；`training` 明确是 P2 占位，不调 train-service、不触发训练。
- `GET /users/internal/settings/{user_id}` 的路径 id 必须是正整数；内部只凭 service token 的 `users:settings:read` 访问，不要求请求带用户 token。没有跨库账号查询，因此对一个没有设置行的正数 id 会懒建默认行（调用方应是持有用户 token 的 SRS）；若 id 缺失/非数字返回 400 `10001`。
- 所有时间字段为 UTC ISO 8601 毫秒（末尾 `Z`）；数值和布尔保持 JSON 原生类型，不转成字符串。成功状态 200，`Content-Type: application/json`；成功 message 为 `ok`。

### 3.4 行为等价与有意差异

| 行为 | 旧实现 | 新实现 | 是否等价 | 原因/影响 |
|---|---|---|---|---|
| 默认值 | 日新词 20、两个开关 true、`universal`、当前书 null | 同左（`current_book_uid` 为 null） | 等效 | 建默认行必须有稳定和唯一来源 |
| 更新范围/约束 | 部分更新；5–50；两种模型值；忽略 null；`current_book_id` bigint | 部分更新；同范围/枚举；删除 `current_book_id`，只允许 `current_book_uid`；显式 null 只清书；未知键 400 | 有意的破坏性差异 | 防静默丢失选书；前端/旧调用需换字段 |
| 行不存在 | GET/内部读 404 `40002` | 先 `INSERT ... ON CONFLICT (user_id) DO NOTHING` 再读，200 默认行 | 有意差异 | docs/02 明确首次读写懒建，新 auth 用户无初始化回调 |
| 用户定位 | `X-User-Id` 可覆盖；HS256 sub 或 token | 仅验签 EdDSA 的正整数 `sub`；忽略一切旧身份头 | 有意差异 | 账号和 token 唯一权威是 auth，封掉旁路 |
| 管理读取身份 | `X-Service`，可选 `X-Internal-Token` | 必须 Bearer service token，`token_use=service` + `users:settings:read` | 有意差异 | 按 docs/02 统一鉴权；无头无法伪造 |
| fsrs-model-status | 返回模型偏好 + P2 占位 | 同形状/占位；设置行缺失时懒建而不是 404 | 主要是等价 | 训练接入留 P2，不引入 train 客户端 |
| 当前书 | `current_book_id` 写入/返回 | 只读写 `current_book_uid`；**不在运行期回退整数旧列** | 有意差异 | 旧列是 bigint，对外要字符串 UID；仓内无可靠映射，见 3.6/§7 |
| 错误/封装 | 有统一信封，但旧 auth 路由各自特例 | 统一 `{code,message,data}`；上述 400/401/403/5xx 映射 | 等效（路由减少） | 与 docs/02 §0.2 和已验证的 Go 服务一致 |
| 并发 PUT | 最后写者胜（无版本） | 仍最后写者胜；单行原子 UPDATE，不回退旧值 | 等效（暂为 §0.3 通则的待确认例外） | docs/02 §0.3 有 `updated_at` 乐观锁通则，但本接口未定义入参，旧实现/SRS 当前也不发送；`updated_at` 只返毫秒、同毫秒两写会碰撞，不能直接当可靠令牌（画布已改用 `canvas_version` 并报告过同类冲突）。见 §7 Q4 |

**必须保持等价的行为（验收逐条核对）**：

- 默认 `daily_new_words=20`、`auto_popup_discern=true`、`hint_enabled=true`、`fsrs_model_kind=universal`、`current_book_uid=null`。
- `daily_new_words` 只能 5–50；`fsrs_model_kind` 只能 `universal`/`personalized`；这两个字段和两个布尔开关都以 JSON 原生类型传输；`updated_at` 是 UTC 毫秒字符串。
- 部分更新：缺省键不改，成功响应返回完整设置；`auto_popup_discern` 与 `hint_enabled` 仍可独立读写；不新增分页/列表/删除接口。
- `GET /users/me/fsrs-model-status` 的字段形状与 `not_started` 占位保持，不能因缺训练就报 500 或凭空变 personalized。
- 设置对象不能暴露 `user_id`、密码、token、内部配置；日志不能打印完整 Authorization、数据库 DSN 或公钥之外的值。

### 3.5 数据读写矩阵

只访问本服务拥有的 `svc_user.user_settings`；不读 `svc_user.users` 的新路径，也不读 auth/SRS 表。鉴权公钥来自 auth-service HTTP，不是数据库。

| 接口/用例 | 读表/列 | 写表/列 | 事务边界 | 表归属服务 |
|---|---|---|---|---|
| `GET /users/me/settings` | `user_settings` 中本 `user_id` 的设置列；响应不暴露内部 `id`/`user_id` | 若无行，INSERT 默认设置（user_id 来自 sub） | 一个短事务：先 `INSERT ... ON CONFLICT(user_id) DO NOTHING`，再 SELECT，提交；并发至多一行 | user-service |
| `PUT /users/me/settings` | 同上 | 缺失先插默认；只 UPDATE 请求提供的白名单列；`updated_at` 由既有触发器置值 | 一个事务：懒建 → 校验/更新 → SELECT 返回；失败回滚，不存在半更新 | user-service |
| `GET /users/me/fsrs-model-status` | `user_settings.fsrs_model_kind`（同 GET 的懒建） | 仅缺行时插默认 | 与 GET 相同的短事务：懒建 → SELECT → 提交 | user-service |
| `GET /users/internal/settings/{user_id}` | 同一行的完整设置（目标 id 来自路径） | 仅缺行时插默认 | 校验 service token 后，每请求一个短事务；不读 users | user-service |
| `GET /healthz` / `GET /readyz` | ready 只 `SELECT 1`（不碰用户数据） | 无 | ready 单次查询超时即 503；无事务 | user-service |

- 懒建使用唯一约束 `uk_user_settings_user(user_id)` 做并发仲裁，不能先 SELECT 再无条件 INSERT。读取已有行不得重置其设置。
- 新用例事务内部使用用户身份参数化查询，禁止拼接 SQL。行不存在或缺少 FK 时只能按失败返回；不在业务事务里创建 users/accounts 行。
- 删除 FK 后的目标模型：`user_settings.user_id` 应对应 `svc_auth.accounts.id` 的跨库值，但**没有跨库外键**、不 JOIN；本服务无法验证账号是否真实存在，信任签过名的 sub 或已授权的 service token。
- 读接口写默认行是契约要求的惰性初始化；若未来要改为注册时预建，需要另改 auth/user 契约，不在本稿范围内。

### 3.6 数据迁移与切换

- **现有数据量不可凭旧文照抄**：`docs/15-v2-跨库改造.md:69` 说当时用户/设置 0 行；但 `docs/16-数据装载决策.md` §1.8/§2 记录实际已装 `svc_user.users=1`、`user_settings=1`，且该行的 `current_book_uid=b_cet4`。执行前必须对实际库重新计数、统计 `current_book_id`/`current_book_uid` 的分布，不能假定 0 行。
- **账号先行**：[auth-service 设计](../../auth-service/design/独立鉴权服务详细设计.md)中的 `svc_user.users → svc_auth.accounts` 数据迁移是**提案、尚未执行**。重写上线前必须由 auth 迁移先保留原 `id`（`sub` 的数字就是 `user_id`）并把旧账号可用 auth token 登录；user-service 自身不读或迁 `users`。旧 `users` 表在 auth 切换完成前不能删。
- **必须另批的 DDL**：当前 baseline 的 `user_settings_user_id_fkey` 会让新 auth 账号执行懒建时违反外键（新账号 id 不在旧 users）。已在 [docs/05 §3](../../../docs/05-progress.md) 登记为 B-15；取得 owner 明确同意后另开数据层 PR，同步 baseline 并临时库回放；本 PR 不写 migration。拟执行语句仅作评审示意：

```sql
ALTER TABLE public.user_settings
  DROP CONSTRAINT user_settings_user_id_fkey;
```

- **旧 current_book_id**：新 Go API 不返回 bigint，也不把数字伪装成字符串；建议只在数据审计确认旧列已无业务值后，走单独获批 migration 清列。若审计发现 `current_book_uid IS NULL AND current_book_id IS NOT NULL` 的行，必须先在离线 ETL 中把旧数值映射为 v2 的字符串 book_uid（不跨库 SQL/JOIN，映射来源需 owner 提供并在执行前确认）；在 remap 完成前阻止切换，不能悄悄返回 null 让用户丢当前书。docs/15 的“双读回退 current_book_id”需据此改写；本 RFC 不把语义不明的整数回退带进新接口。
- **建议先做的只读审计**（只设计，不执行）：`SELECT count(*) FILTER (WHERE current_book_uid IS NOT NULL) AS with_uid, count(*) FILTER (WHERE current_book_uid IS NULL AND current_book_id IS NOT NULL) AS needs_remap, count(*) FILTER (WHERE current_book_uid IS NULL AND current_book_id IS NULL) AS no_book FROM user_settings;`，另核对 `users.id` 与 auth accounts 的 id 集合。
- **切换顺序**：auth 账号迁移/客户端上 `/auth/*` 可登录 → 备份并记录行数/关键设置 → 独立获批的 FK migration（先回放验证）→ 数据审计/必要 remap → 停旧 Python 写流量 → 部署新 Go，网关把 `/users` 指到同端口的 Go → 验 `/readyz`、400/401/403 负例、真实 token 读写与 SRS 选书 → 稳定后单独清理 `users` 表、`current_book_id` 列和旧 Python。**不双写；新旧进程不能同时写 `svc_user`**，只读比对如需要也不能代替切换验收。
- **上线门槛**：新旧链路的用户键还是同一个 numeric id；SRS 要在真实环境中得到 user token 的合法 `sub`。auth 未迁完、FK 未获准移除、或存在未映射的旧 current_book_id 时，本重写不应放量。

### 3.7 测试迁移

| 旧测试/用例 | 新测试位置（提案） | 覆盖点 | 状态 |
|---|---|---|---|
| `test_api.py` 的 register/login/me/重复邮箱/错口令 | 删除，由 auth-service 自己的测试覆盖 | 账号与 token 行为不再属于 user-service；新服务这些路径应为 404 | 待实现 |
| `test_security.py` 的 scrypt/HS256 过期 | 删除，改 `internal/auth` 验签测试 | EdDSA/JWKS/kid/iss/aud/exp/iat/token_use/sub/scope 负例；不识别 HS256/none/旧头 | 待实现 |
| `test_api.py` 设置默认、PUT 25/personalized、daily60 400、fsrs 占位 | `internal/httpapi` + `internal/repo` 的 Go 集成/契约测试 | 默认五字段、部分更新、范围/枚举/类型/未知键、null 清书、响应 full shape、状态码 400/401/403/500 | 待实现 |
| 旧内部 settings 的字段断言 | 同上的内部接口类测试（service token） | scope 错/缺/token 角色错均拒绝；`user_id` 路径、响应新增 current_book_uid、懒建；用户 token 不通过 | 待实现 |
| `test_integration_pg.py` register→login→me→settings→internal | `internal/repo/*_integration_test.go`，`USER_TEST_DATABASE_URL` opt-in | 真 PostgreSQL 回放 baseline + 获批 migration；现有行不重置；计数/锁/提交；无 mock 仓储 | 待实现 |
| 旧 `/users/healthz` 断言（如有） | HTTP 测试 /部署 smoke | `/healthz` 活；`/readyz` 查 DB，断库给 503；不泄露数据库信息 | 待实现 |

- **不 mock 跨服务**：不写 fake auth/JWKS 服务，不写内存假仓储代替真库。用真实 auth-service 和其签发的 access/service token 走通正向/过期/缺 scope 用例；无效签名/kid 等构造可做纯解码负例。若测试依赖 auth 的公共端点，使用隔离测试配置，不把密钥提交仓库。
- **真库验收**：`go vet ./...`、`go test ./... -count=1`；对独立临时库跑原 baseline + 获批 DDL migration，核对表数/索引/约束和行数，测试结束删除临时库。未获批 FK 前只允许已存在用户的功能测试，不能把失败当通过。
- **并发/边界**：同 user 两个首次 GET 并发只产生一行；空 PUT；JSON null/字符串数字/布尔字符串/未知键；daily 5 与 50 合法、4 与 51 非法；`current_book_uid` 长度 32/33；`updated_at` UTC 毫秒；`fsrs_model_status` 缺行也 200；重复 PUT 幂等语义；DB 错不回显 DSN。
- **跨服务验收**：SRS 当前 Go 实现以真实用户 access token 调 `PUT /users/me/settings` 改当前书，再以带 `users:settings:read` 的 service token `GET` 读回；断言值为新 `book_uid`。同时先把 SRS 错默认端口/URL 修正。仅 HTTP 层单测不算完成。
- **共享 golden/向量**：auth 设计提到的共享验证向量文件当前仓库不存在；本实现通过与真实 auth-service 签发的 token 做兼容验收，并把声称规则/字段固化在 docs/02 §2.1。若后续 auth 抽出 `verification-vectors.json`，user-service 直接消费该文件，避免复制漂移。

### 3.8 文档同步清单

> 以下是实现 PR 必做项；本设计 PR 只新增本稿并更新进度中的 user-service 状态，不越界改契约。

- [ ] [docs/01-architecture.md](../../../docs/01-architecture.md)：确认 user-service 只保留设置/模型状态、auth JWKS/service token 边界，删旧职责/旧内部凭证描述。
- [ ] [docs/02-api-contract.md](../../../docs/02-api-contract.md)（交汇接口需双方确认）：字段级同步四个接口、错误码、懒建、service scope；把第 130 行仍写“待重写”的注记改为当前状态，并消除第 176 行“uid 定位用户”与 §2.1 数字 sub 的冲突。
- [ ] [docs/03-db-schema.md](../../../docs/03-db-schema.md)：确认 user_settings 目标列、无 FK、旧 users/current_book_id 的删除状态；与最终 baseline 保持一致。
- [ ] [docs/04-dev-handbook.md](../../../docs/04-dev-handbook.md)：启动顺序/健康检查、端口与只用 auth token 的说明。
- [ ] [docs/05-progress.md](../../../docs/05-progress.md)：只改 user-service 行与 B-11/B-12（及新增的 FK 阻塞），填实现/测试/部署证据，关闭完成项；本设计 PR 已登记待评审。
- [ ] [docs/09-前端接口冻结清单.md](../../../docs/09-前端接口冻结清单.md)：设置页从临时 SRS today 切到 user-service 的字段/响应和 Authorization；明确没有 timezone 字段，时间由 SRS 处理。
- [ ] 根 `README.md`、`db/README.md`、[services/user-service/README.md](../README.md)、`docs/api/user-service.openapi.json`：改成 Go v2 当前实现，删除旧 Python 接口/旧 env 指引，再与 02/代码互证。
- [ ] `docs/15-v2-跨库改造.md`、`docs/16-数据装载决策.md` 及旧 SRS/鉴权决策：把“双读 current_book_id”和“0 行可跳过”改成与审计结果一致的说明，不删历史依据。
- [ ] 实现 PR 的第一行写 `依据：services/user-service/design/user-service-v2重写设计稿.md`；拆分为骨架/config/store → 核心用例 → HTTP → 真实联调/运维切片。

---

## 4. 影响面

| 维度 | 影响 |
|---|---|
| 表 / 列 | `user_settings` 现有结构和现有行保留；新增依赖是移除 `user_settings_user_id_fkey`（另批）；`current_book_id` 停止使用并另行移除；旧 `users` 的删除归 auth 迁移。无需新表/索引（现有唯一 `uk_user_settings_user` 已被懒建使用）。 |
| 接口 | user-service 的 8 个旧接口操作缩减为 4 个设置/模型接口 + 健康；旧 register/login/me/verify 与弱凭证退役；响应字段换 `current_book_uid`。SRS 的 PUT/内部 GET 已按新契约准备好。 |
| 服务 | auth-service 必须可签发/验签并已迁账号；user-service 去掉账号职责；srs-service 依赖设置读写才能选当前书；read/统计无需改（不在此接口链）。 |
| 已存数据 | 先审计记录数；保留原先真正的设置值，尤其已存在 current_book_uid；旧 current_book_id 非空且无 uid 需 ETL，不经跨库 JOIN。 |
| 文档 | 见 §3.8 全清单，重点是 02/03/05/09 与 OpenAPI；discovery/reference 里旧的 endpoint 示例要同步。 |
| 依赖 / 配置 | 新加 JWKS URL/issuer/audience 与 DB URL；删 JWT 密钥、旧内部 token/env 默认；SRS 错默认地址/端口要修，auth 需要已分配 users:settings:read scope。 |
| 部署 | user-service 当前未部署，切到 Go 时一次只保留一个写者；根 ready 依赖 DB，auth JWKS 依赖公网/内网可达的 auth；在备份和 migration 前不切流量。 |

---

## 5. 回滚方式

- **本设计 PR**：纯文档，revert 本提交即可，无数据或运行代码回滚。
- **实现前快照（必须）**：执行人先给 `svc_user` 做可恢复备份，例如 `pg_dump --format=custom --file=.local/backups/<UTC时间>-svc_user.dump <连接>`（路径仅示意，`.local` 已被 gitignore，不提交、不在文档记录凭据）；核对退出码/校验和并恢复到临时库验证。DDL 前还需 schema-only 快照和行数/关键设置导出。
- **DDL 回退草案（只供后续 migration 评审；本 PR 不执行）**：先停写。对已经获批执行的 FK 删除，若还没有迁入后的新账号行（每条 user_id 仍能在 `users` 找到）才可执行以下语句；若已有新账号/新设置行，`ADD CONSTRAINT` 会失败，禁止强加约束或删行，改走快照恢复或保持去掉 FK 的当前 schema。

```sql
-- 回退外键（仅在无违例 user_id、已停写并批准时；否则恢复快照）
ALTER TABLE public.user_settings
  ADD CONSTRAINT user_settings_user_id_fkey
  FOREIGN KEY (user_id) REFERENCES public.users(id);
```

- **旧列/旧表清理的回滚**：`ALTER TABLE public.user_settings DROP COLUMN current_book_id;` 只能在停用新代码读取且数据层单独获批后执行；若必须撤回，恢复 schema 可用 `ALTER TABLE ... ADD COLUMN current_book_id bigint;`，但数据不能凭空恢复，必须从 DDL 前快照/导出回填，不能把多值压成一个整数或直接从 SRS 库 JOIN。`DROP TABLE svc_user.users` 是 auth 迁移的独立审批，不在本稿建议窗口；别删后拿 Go 回滚掩盖。
- **代码/配置回滚**：切流前保留旧 Python 镜像/进程作为只读备选；**切流后旧 Python 无法接受 auth EdDSA token，且仍按 current_book_id 写入，不能作为正常回滚写者**。回滚目标是上一个可兼容 Go 版本及配置（若已有）；首次上线故障先停写、恢复快照/修复前向 bug，而不是直接拉起旧 Python 写 v2。
- **已产生新数据**：先导出切换后的 `user_settings` 关键字段、user_id 集合和 auth 账号变更，再决定恢复快照；恢复快照会丢切换后的设置变更和可能的新账号，需 owner 明确接受。不能为了回滚把 auth 新账号从 accounts 删除或回写到旧 users；跨服务回滚顺序要 auth 和 user 一起评估。

---

## 6. 验收标准

| 检查项 | 标准 | 怎么验 |
|---|---|---|
| 行为等价 | §3.4“必须保持等价”的默认值、更新范围、部分更新、模型状态占位、响应形状逐条通过；有意差异在 02/09 有记录 | Go HTTP/单元测试 + review diff |
| 接口契约 | docs/02 字段与实现一致；OpenAPI 更新；统一信封和错误码无遗漏；旧 auth 路由不存在 | 契约测试、真实请求、OpenAPI diff |
| 鉴权/负例 | 有效 EdDSA token 放行；缺/坏/过期/HS256/none/错 kid/iss/aud 拒绝；service token 与 scope 错分 401/403；不认任何旧头 | `internal/auth`/HTTP 测试 + 真 auth-service token |
| 懒建/数据迁移 | 每个设置用例首次读/写得到默认行；已有行和值不被重置；并发首次 GET 仅一行；行数/关键值前后对照；FK 移除后 auth 新用户的设置行可懒建 | 真 PostgreSQL 集成，临时库回放最终 baseline+migration；SQL 行数核对 |
| 旧数据 | 旧 `current_book_id` 非空且无 uid 的行有书面映射或阻止切换；不跨库 JOIN；无漏映射 | 审计 SQL 输出 + owner 签字记录；ETL 结果抽样核对 |
| 跨服务连通 | 真实 SRS 调 PUT 改书，再由内部 GET 读回成功；SRS 默认 :8001/:8002 冲突配置修正并验 | 端到端 smoke 日志（脱敏），不写主机名 |
| 性能/超时 | 常规请求最多一个短事务/多次常量查询，无 N+1；ready DB 慢则 503；请求不挂死（设定实现超时并测） | 本地基准 + ready 断库负例 |
| 旧实现清理 | 切换稳定后删 `services/user-service/app`、tests/pyproject 或明确归档；全仓用户设置旧路径引用为 0；old column/users 清理有独立记录 | git diff、rg/grep 结果、data layer 验收 |
| 文档同步 | §3.8 全部勾选；链接检查 0 断链；02/09 双方确认 | 本地 relative-link checker + PR review |
| 敏感信息 | 无口令、DSN、私钥、公网 IP、主机名；响应/日志不含 Authorization 或数据库连接串 | git diff --cached + 推送后远端 diff 扫描 |

## 7. 待确认项

| 编号 | 问题 | 建议 | 负责人/结论 |
|---|---|---|---|
| Q1 | 是否同意移除 `user_settings_user_id_fkey`，并另开获批 migration？移除前 auth-service 新账号不能懒建设置行；移除不需要新列或删除既有行。 | docs/05 已登记 B-15；取得明确数据层同意后，单 PR 写 migration+baseline、快照、临时库回放。 | owner / 待确认 |
| Q2 | 旧 `current_book_id` 要按 docs/15 做“双读回退”吗？现有契约返回字符串 UID，仓内没有 bigint→uid 映射，不能无脑 CAST；docs/15 的 0 行与 docs/16 的已装 1 行矛盾。 | 不运行期回退；执行前审计，若发现 uid 为 null 且旧值非 null，先由 owner 提供 ETL mapping 再切，否则阻止切换；旧列此后单独删。 | A 线 + owner / 待确认 |
| Q3 | `PUT` 显式 `current_book_uid:null` 是否能清空当前书？未知字段（含旧 `current_book_id`）和 null 的非书字段是否 400？ | 允许 current_book_uid 的 null 清空；其它 null/未知键/旧字段拒绝 400 10001，防静默丢设置；若产品要求当前书必选，可改为拒绝清空。 | owner / 待确认 |
| Q4 | docs/02 §0.3 有“写操作（评分、保存画布、切换模型）用 `updated_at` 乐观锁”的通则，设置 PUT 算不算在内？本接口未定义版本入参，旧实现与 SRS 都不发送；`updated_at` 又只返毫秒，同一毫秒的两次写拿到的令牌相同。 | 本期保留最后写者胜，并在 docs/02 明确设置 PUT 不在该通则内（或把通则限定到列出的接口）。若必须加锁，应新增稳定版本字段/条件请求并同步 SRS 与前端；不能只比较毫秒时间戳，另开契约 PR。 | owner / 待确认 |
| Q5 | auth-service 的账号迁移还没有执行；SRS 默认端口也仍是错的（:8002 / 8001），由谁先改？ | auth 按自己设计先完成账户迁移和 users:settings:read 分配；SRS 配置默认在单独小 PR 修；两边是 user-service Go 联调的发布门槛。 | A 线 / 排期待确认 |

## 提 PR 时的自查

- [x] 只改文档，未写代码 / SQL migration / seed / 部署脚本（上文 SQL 只是回退/DDL 设计示意）
- [x] 0–7 节都已填，回滚路径不空；旧→新映射、兼容矩阵、行为差异、测试迁移、数据读写矩阵齐全
- [x] 影响面覆盖 auth、SRS、前端、数据、部署和文档；未把未落实的 DDL 说成已批准
- [x] 未复制口令/密钥/公网 IP/主机名；只写环境变量名与 gitignored 路径示例
- [x] 相对链接已检查；新决策/待确认单列于 §7，没有把口头同意当定论
