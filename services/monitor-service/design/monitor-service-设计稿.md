# monitor-service 设计稿：上线后的访问、登录、学习监控与公网管理后台

> 状态：**修订 v2 设计 PR #108 已合并（2026-12-23）；代码和 DDL 未开始。** 正文中的“待评审”为设计期表述。owner 已确认 Go 与 §2.10 所列 Q1/Q2/Q3/Q5/Q6/Q7，并新增「管理后台公网上线、独立账户体系、不同路由、MVP 图表化」要求（§2.11 为据此给出的方案）。
>
> 关联：[进度看板](../../../docs/core/05-progress.md)、[架构](../../../docs/core/01-architecture.md)、[API 契约](../../../docs/core/02-api-contract.md)、[数据库 schema](../../../docs/core/03-db-schema.md)、[PRD](../../../docs/core/00-PRD.md)、[stats-service 设计稿](../../../docs/historyDesign/services/stats-service/design/stats-service-设计稿.md)。

## 0. 元信息

| 项 | 值 |
|---|---|
| 主题 | 上线后运营监控：访问、登录、学习人数的日报口径 |
| 作者 | lead |
| 日期 | 2026-12-23（v2） |
| 范围 | 新服务 `monitor-service` 与运营前端 `apps/admin`；最小改动 `auth-service`、`srs-service` 与网关；不碰计费 |
| 状态 | 修订 v2 设计 PR #108 已合并（2026-12-23）；代码、DDL 未开始 |
| 依据基线 | `origin/main` `bdb5ff3`（2026-12-23） |
| 已定技术栈 | **Go（chi + pgx）**；owner 2026-12-23 同意此推荐 |
| 已确认 / 待评审 | Q1/Q2/Q3/Q5/Q6/Q7 已确认（§2.10）；公网 `/admin/`、独立管理员身份域与三组图表的细则见 §2.11，待本次评审 |
| 后台前端（建议） | `apps/admin`：React 19 + Vite 7 + TypeScript，复用 `apps/reader` 的做法；不引图表库，用原生 SVG；随本稿评审 |

## RFC 摘要

1. **问题**：上线后要回答「有多少人访问、多少人登录、多少人今天学习了」。现有网关只有一行文本日志（含 query 的 `$request`）；`auth_sessions.created_at` 混有注册建会话与 refresh 轮换；`study_attempts` 只有逐用户导出，没有全站去重计数。
2. **主方案**：新增独立 `monitor-service`（Go）与 `svc_monitor`。网关新增一条不含 query 的 JSON access log，服务只读该日志并用当日 HMAC 访客摘要算 PV/UV；auth 在密码登录成功时写 `login_events`，提供全站日聚合内部接口；srs 提供 `study_attempts.created_at` 的日聚合内部接口；monitor 每 5 分钟采集并落入自己的日表。公网只开 `/admin/` 运营前端与带独立管理员会话的 `/admin/api/*`；MVP 用三组 SVG 图表展示 PV/UV、登录/注册、学习人数。
3. **口径**：所有日期固定按 `Asia/Shanghai` 自然日（`[00:00, 次日 00:00)`）；访问是「HTTP HTML 页面加载」的 PV / 按 IP 日去重 UV，不是实名人数；登录只算成功密码登录的去重账号，注册单列；学习为「当日有任意已接受 `study_attempts` 的去重用户」（含 `quick_known`，owner 已确认）。
4. **边界**：跨服务只走 HTTP + service token，只读聚合，不跨库、不传 user token。唯一公网业务入口是登录后的运营后台；管理员身份域独立于 auth-service 的用户账号，不复用用户 token；数据缺失不得写成 0。
5. **影响**：新增 1 个服务、1 个运营前端、1 个库（原 4 张指标表 + 本次 2 张管理员表）、1 张 auth 事件表与 1 个 srs 索引；改网关；改 `docs/core/01`、`02`、`03`、`05` 与服务 README。原设计方向 owner 已确认；新增管理员表与具体 DDL 仍按 `AGENTS.md` §2 完成审批、migration、baseline 与临时库回放。
6. **回滚**：本设计 PR revert 即可；上线后先摘 `/admin/` 与 `/admin/api/`、停 monitor 并撤销新 scope/路由，不默认删历史表；彻底卸载的 SQL 见 §4。
7. **付费意愿**：这三项只是使用活跃度，**不能推出付费意愿**；在定义真实的付费意向动作前不新增任何「付费率」。

## 1. 要解决什么问题

### 1.1 目标

上线进入市场阶段后，运维每天能看到三个主指标并知道统计截止到什么时候：

- 有多少人访问：今日页面访问量（PV）与按网络来源去重的访客（UV）；
- 有多少人登录：今日成功密码登录的去重账号数，同时单列新注册账号数；
- 有多少人今天学习了：今日有过已接受学习作答的去重账号数。

需要可复现、可回看、不做跨库查询；上游故障、采集失败和「真的为 0」必须可区分。第一版给持有独立管理员账号的运营/运维查看（公网登录，见 §2.11），不面向学习用户。

### 1.2 设计时点事实（2026-12-23）

| 事实 | 现状 | 对三问的影响 |
|---|---|---|
| 网关访问日志 | `deploy/gateway/nginx.conf` 只有 http 级 `main` 文本日志；`$request` 包含 query 参数，无结构化字段 | 不能直接可靠解析为 PV/UV；query 还有隐私风险，监控不能照搬 |
| 登录审计 | `auth-service` 没有登录事件表；`auth_sessions.created_at` 同时被注册（`CreateAccountWithSession`）、密码登录（`CreateSessionAndClearFailures`）与 refresh 轮换（`RotateSession`）写入；`accounts` 无 `last_login_at` | 仅按 session 计登录会把注册和 refresh 混进来，也拿不到「每个账号一天只算一次」 |
| 学习记录 | `db/baseline/03-svc_srs.sql` 的 `study_attempts` 有 `user_id`、`created_at`（UTC 语义的无时区 timestamp）、`stage`，但没有全站的按日 distinct 汇总；现有 `stats-service` 只按用户查 `/stats/today`，`srs` 只有必填 `user_id` 的逐用户导出 | 不能复用 stats；需要 srs 新内部聚合接口。`study_attempts` 也没有以 `created_at` 开头的全局索引 |
| 网关的内部路径保护 | `nginx.conf` 的 403 正则只覆盖 `users/srs/words/read/stats` 的 `/internal`，**没有覆盖 `/auth/internal`** | 新增 auth 聚合接口前必须补 deny 规则，否则它会被 `/auth/` 代理到公网 |
| 现有看板与管理员身份 | 没有管理员后台、监控面板，也没有运营管理员账号体系 | owner 2026-12-23 要求公网管理后台、独立管理员账户、不同路由、MVP 图表化；需新增独立身份域，不能复用用户 token（§2.11） |

### 1.3 不做 / 不等于

- **不做付费意愿的推断**。使用量高不等于愿意付费；不能把 UV、登录、学习数或它们的比值叫「付费率」。之后要观察付费意愿，得先定义可验证的动作（例如点击某价格、提交内测/预约、真实支付尝试），再单独设计采集与口径。
- **不把比值叫转化率**。访问 UV 来自网关 IP 摘要，登录/学习来自账号；两者没有可连接的标识，且「今天学习的人」不必今天登录过（access token 可复用）。`study_users / login_users` 等不能当注册转化、付费转化或留存。
- **不做留存、前一日回访、完成率、正确率、学习时长、按用户分析**。第一版只有 §2.2 的 5 个日计数。
- **不接第三方分析 SDK、不出前端埋点、不上 Prometheus/Grafana/ClickHouse/ELK**；不新增依赖。
- **管理后台只做本稿的聚合图表 MVP**。不做通用 BI、导出/下载、告警、自定义看板、多角色/RBAC、自助注册/找回密码或 MFA；管理员由部署主机 CLI 建号，账号归 monitor-service 的后台身份域（§2.11），不复用用户 token。
- **不给 `stats-service` 加全站接口**。它是按已验用户 token 返回个人统计的只读服务，没有「全站管理员」概念。

## 2. 方案

### 2.1 结构与边界

```text
学习用户 ──► nginx gateway :80 ──► 现有 /auth /users /srs /words /read /stats、/app、/reader 等
运营管理员 ─► nginx gateway :80
              ├─ /admin/、/admin/assets/* ──► /opt/admin（apps/admin SPA）
              ├─ /admin/api/* ──► 127.0.0.1:8006 monitor-service（独立管理员 cookie 会话）
              ├─ 原有 /var/log/retain-gateway-access.log（main，保持原样）
              └─ 新增 /var/log/retain-gateway-access-monitor.log（JSON，不含 query）
                                   │ 只 tail，按完整换行提交 offset
                                   ▼
                         127.0.0.1:8006 monitor-service ──► svc_monitor（指标 + admin 账号/会话）
                                   │ service token + 最小 scope
                                   ├──► auth-service  /auth/internal/metrics/daily
                                   └──► srs-service   /srs/internal/metrics/daily
```

- 新服务名 `monitor-service`，Go（chi + pgx），建议监听 `127.0.0.1:8006`（不占现有 8001–8005）。systemd 常驻，与其它服务同构。
- `monitor-service` 只读写自己的日志文件和它自己的库；读取 auth/srs **只通过 HTTP 聚合接口**，不连 `svc_auth` / `svc_srs`，不写任何业务表。
- 只向 auth/srs 要「每天一个数字」，上游响应与 monitor 的落库都**不包含 user_id、IP、邮箱或明细行**。
- 公网只新增两条路由：`^~ /admin/` 提供 `apps/admin` 静态文件，`^~ /admin/api/` 反代 monitor；只有 `POST /admin/api/auth/login` 可在无会话时调用，其余管理 API 都要管理员 cookie。网关不暴露通用 `/monitor` 或旧的 `/monitor/daily`。
- 管理员账号/会话（`svc_monitor.admin_accounts` / `admin_sessions`）是 monitor-service 的独立运营身份域；不读写 `svc_auth`，不复用用户账号、用户 JWT 或 service token。这是对 `docs/core/01` §5「auth-service 是账号与 token 的唯一权威」的边界补充：该句限定为用户身份域，实施 PR 必须同步改写 `docs/core/01`。
- auth/srs 新增的内部接口必须同时满足：在网关 403、只接受 `token_use=service`、只接受指定 scope、只返回聚合。

### 2.2 指标口径（v1；owner 2026-12-23 已确认）

日期一律是**固定的 `Asia/Shanghai` 自然日** d：`d 00:00:00`（含）至 `d+1 00:00:00`（不含）。边界用 IANA 时区换算成 UTC 再与库中 UTC 语义的时间比较，不手写 +8 小时。`generated_at` 所属上海日期是「今天」。用户在别的时区时，看到的是统一的上海业务日，不按个人时区切。

| JSON 字段 | 对外叫法 | 口径（已确认） | 数据源 |
|---|---|---|---|
| `visits.pv` | 页面访问量 | 网关中满足 §2.3「页面加载规则」的请求条数（含重复访问） | 新 JSON access log |
| `visits.uv` | 访问访客数 | 这些请求中不同 `visitor_digest` 的个数；按当日 `$remote_addr` 的 HMAC 去重，**不是人数** | 新 JSON access log |
| `auth.login_users` | 登录人数 | 窗口内成功完成密码登录的去重账号数 | auth 新 `login_events` |
| `auth.register_users` | 注册人数 | 窗口内新创建账号的去重账号数（与登录分开） | `accounts.created_at` |
| `study.users` | 学习人数 | 窗口内 `study_attempts` 至少有 1 行（已接受作答）的去重 `user_id` 数；含 `quick_known` | srs `study_attempts` |

补充：

- `study_attempts` 的存在就是「已接受」：被拒或回滚的作答不入表；正常作答先写 pending attempt，之后才回填 `review_record_id`，因此**不能**只数 `review_record_id IS NOT NULL`。v1 已确认口径不按 `stage` / `rating` / `choice` 过滤，**包含 `quick_known`**。
- 「完成今日计划」是更严的备选口径，需要另外确定计划完成判定和用户时区语义；本稿不新增 `completed_plan_users` 字段。
- 「登录」只来自密码登录成功事件；注册成功自动发 token、refresh 轮换、logout、失败/锁定尝试都不计。新注册且同次流程拿到 token 的人只进 `register_users`，不进 `login_users`。
- 以上四类用户群体**不能互相当分母/分子**，也不能把 PV/UV 与账号数相加。
- 空数据的语义：上游返回成功且该日确实没有请求/登录/作答时返回 `0`；从未成功采集或上游失败时返回 `null`，并在 `sources` 中标 `missing` / `stale`，**绝不能把失败降为 0**。

### 2.3 访问：网关 JSON 日志与页面规则

1. 在 http 级保留 `access_log /var/log/retain-gateway-access.log main;`，并**同层**追加一条 JSON 格式日志（示意）：

   ```nginx
   log_format monitor_json escape=json
     '{"time":"$time_iso8601","remote_addr":"$remote_addr","method":"$request_method","uri":"$uri","status":$status,"content_type":"$sent_http_content_type"}';
   access_log /var/log/retain-gateway-access-monitor.log monitor_json;
   ```

   追加在 http 级才会与原 `main` 同时生效；若只在 server 级新写一条，会停止继承原 `access_log`，不能这样做。`$uri` 不含 query，`$request` 不写入新日志；不记录 referer、User-Agent、Cookie、Authorization、请求体、响应体。现有 `main` 日志不动。
2. **页面加载规则**：`method == GET` 且 `status ∈ {200, 304}` 且响应 `Content-Type` 的媒体类型为 `text/html`。API 的 JSON、JS/CSS/字体/图片、重定向、404/5xx、HEAD、健康检查都不计。用状态 + 内容类型判断，不维护会漏新路由的路径白名单。实现前须验证 Nginx 304 仍带 `Content-Type`；若实测某类正常页面不满足，应先改规则并通过用例，不得默默少算。
3. **访客摘要**：`visitor_digest = HMAC-SHA256(K_visits, date + '\0' + remote_addr)`；`K_visits` 是仅存在本地秘密配置的密钥（不入库、不进仓库）。只存 32 字节摘要，不存原始 IP；按日换输入所以跨日不可连接。IPv6 先按同一规范形式归一。
4. 局限：同一个 NAT/校园网出口会被算成一个 UV，换网络的人会被算成多个；v1 **不剔除爬虫**（新日志不记录 UA）；SPA 内部路由跳转不产生网关请求，所以 v1 的「访问」只是页面加载/刷新。对外展示应写明「按 IP 日去重访客」。
5. 在新内部路由生效前，于网关补 `location ~ ^/auth/internal(/|$) { ...403 统一信封... }`。现有 `/srs/internal` 403 规则已覆盖新 srs 接口。除 §2.11 的 `/admin/` 静态入口与带会话的 `/admin/api/*` 外，网关不新增通用 `/monitor` 路由。
6. 新日志要有只允许 monitor 服务账号只读的权限，并纳入现有轮转/续读；实现 PR 要给出配置位置与权限证据，不依赖碰巧存在的手工 logrotate。

### 2.4 登录：auth 的新事件与新聚合接口

**存储**：在 `svc_auth` 新增 `login_events`（建议形状，实施前按 `docs/core/03` / baseline 的约定定稿）：

- `id` 主键；`user_id`（账号内部 id，不出视图）；`created_at`（UTC 语义，`timestamp without time zone`，与现有 auth 表一致）；
- 对 `(created_at, user_id)` 建索引，供按日 distinct 查询。不存邮箱、IP、User-Agent 或 token。

**写入点**：只在 `POST /auth/login` **密码校验成功且会话创建成功**的同一数据库事务里写一条；token 签发发生在事务之后，因此「登录成功」从本服务语义上以会话创建提交为准。任何失败、锁定、`register`、`refresh`、`logout` 都不写。现有 `CreateSessionAndClearFailures` 用的存储函数需要把插入事件纳入同一事务，不能先 commit session 再单独写一条（否则会丢事件）。`register_users` 走 `accounts.created_at`，不靠 login_events。

**内部接口**（建议名，字段是设计要冻结的部分）：

```http
GET /auth/internal/metrics/daily?from=2026-12-22&to=2026-12-23
Authorization: Bearer <service token>
```

- 新 scope：`auth:metrics:read`，只发给独立的 monitor service client；不复用 stats 的 client/token。
- `from` / `to` 必填、闭区间、上海日期；`from > to`、非法日期或 span 超过 90 天 → 400 统一信封。无数据的成功日期也要返回 `0`。
- 响应 `data`：`timezone`（固定 `Asia/Shanghai`）、`from`、`to`、`computed_at`（UTC 毫秒 `...Z`）、`days: [{date, login_users, register_users}]`（按日期递增、逐日不缺）。不返回账号明细。
- 权限不足 403、token 无效 401、内部错误 5xx 使用 `docs/core/02` 的统一信封，不得用「空 days」表示错误。

### 2.5 学习：srs 的日聚合内部接口

在 `srs-service` 新增（建议名）：`GET /srs/internal/metrics/daily?from=...&to=...`，新 scope `srs:metrics:read`，鉴权、日期规则、90 天上限、`timezone/from/to/computed_at` 和错误语义同 §2.4。`data.days` 每项是 `{date, users}`。

- 对 `study_attempts.created_at` 落在上海日 UTC 半开区间的行，`COUNT(DISTINCT user_id)`；所有已入表作答都算（含 `quick_known`，owner 已确认）。不看 `review_record_id`、`stage`、`rating`。不按 `study_plans.local_date` 分组（那会漏掉计划日期外实际发生的作答，也会混入个人时区）。
- 现在 `study_attempts` 没有以 `created_at` 开头的全表索引；每 5 分钟全表扫描不可接受，建议在同一 migration 加 `(created_at, user_id)` 索引（待数据层批准）。查日均不需要拉明细。
- 写入/回滚事务与「已接受」的既有语义不变；不新表、不改 attempts 列。本稿不含「完成今日计划」口径；如以后要另一个口径，另立设计。

### 2.6 monitor 的落库与采集（`svc_monitor`，待批准）

新建库与角色 `svc_monitor`（一服务一库一角色）共 6 张表：下表 4 张采集/指标表，`admin_accounts` / `admin_sessions` 2 张后台身份表见 §2.11。

| 表 | 关键列 / 用途 |
|---|---|
| `daily_metrics` | `metric_date date PRIMARY KEY`，`visit_pv`、`visit_uv`、`login_users`、`register_users`、`study_users`（均为可空整数），`updated_at`；一行一天。NULL 表示从未成功采集 |
| `visit_visitors` | `(metric_date, visitor_digest bytea)` 主键；只为当日 UV 去重，不存 IP。建议 30 天后清理（可再确认） |
| `gateway_log_cursor` | `stream_id text PRIMARY KEY`、`file_identity text`（dev+inode，或等价文件标识）、`offset bigint`；重启/轮转后从正确位置续读 |
| `metric_source_state` | `source text PRIMARY KEY`（visits/auth/study）、`last_attempt_at`、`last_success_at`、`last_error_code`（稳定短错误码，不存原始错误正文）；API 用它判断 `ok` / `stale` / `missing` |

**采集循环**（同一进程里，启动后立即一次，此后约每 5 分钟）：

1. **日志**：只读已换行结尾的完整行；对满足页面规则的请求在同一个事务中增加 PV、插入当日摘要（`ON CONFLICT DO NOTHING`）、重算该日 UV，并把 cursor 推进到该行之后。事务提交前崩溃则全部回滚，重启重放不会双计；遇到不可解析的坏行不推进 cursor并报错，不静默跳过。日志轮转时先读完旧文件的尾部再切新文件；文件标识/offset 对不上时停止并报警。
2. **auth / srs**：每轮取「昨天—今天」的上海日期（闭区间），用 monitor 自己的 service token 调两个内部聚合端点；用 `INSERT ... ON CONFLICT (metric_date) DO UPDATE` 写覆盖值，并把该 source 的 `last_success_at` 置为本次成功时间。日期范围、零值要完整覆盖；上游报错时**不覆盖已有数值**，只更新 `last_attempt_at` 与错误状态。
3. **补数**：需要补过去窗口时使用本地 CLI（如 `monitor-service backfill --from ... --to ...`，不经网络 API）；范围仍受 90 天上限。首日之前没有访问日志摘要和 login_events，无法回溯登录历史，不得伪造。v1 从启用起积累。
4. 服务繁忙、日志积压或上游慢时不能阻塞 HTTP 读取；失败保留上一份成功快照并显式 stale，HTTP 查询仍可读。

**指标查询接口**：`GET /admin/api/metrics/daily?from=YYYY-MM-DD&to=YYYY-MM-DD`，必须携带 §2.11.2 的管理员会话 cookie；无会话 401，不读 Authorization 里的用户 token / service token。from/to 必填、闭区间、≤90 天。示意响应：

```json
{
  "code": 0, "message": "ok",
  "data": {
    "timezone": "Asia/Shanghai",
    "from": "2026-12-22", "to": "2026-12-23",
    "generated_at": "2026-12-23T11:15:00.000Z",
    "days": [
      {
        "date": "2026-12-22",
        "visits": { "pv": 120, "uv": 45 },
        "auth": { "login_users": 12, "register_users": 3 },
        "study": { "users": 8 }
      },
      { "date": "2026-12-23", "visits": {"pv": null, "uv": null}, "auth": {"login_users": null, "register_users": null}, "study": {"users": null} }
    ],
    "sources": {
      "visits": { "state": "ok", "last_attempt_at": "2026-12-23T11:10:00.000Z", "last_success_at": "2026-12-23T11:10:00.000Z" },
      "auth": { "state": "stale", "last_attempt_at": "2026-12-23T11:10:00.000Z", "last_success_at": "2026-12-23T10:55:00.000Z", "error": "UPSTREAM_UNAVAILABLE" },
      "study": { "state": "missing", "last_attempt_at": null, "last_success_at": null, "error": null }
    }
  }
}
```

- `sources.*.state`: `ok` = 最近一次尝试成功；`stale` = 有成功历史但最近一次失败或超过 15 分钟没有成功；`missing` = 从未成功。`error` 只放短码，不放上游原文；全部健康时 `error` 为 null。
- `days` 缺数据/失败时字段是 JSON `null`，不能写 0；成功且真实无活动是 0。
- 查询只读 monitor 自己的库；不自触发上游扫描。`/healthz`、`/readyz` 仍是回环直连、不经网关。若 DB 不可用返回 5xx（不用空数组伪装成功）。
- 指标接口不提供写接口；管理后台的登录 / 注销 / 改密写接口见 §2.11.3，图表页面见 §2.11.4。

### 2.7 隐私与留存

- monitor DB 不存原始 IP、`$request_uri`、query、referer、UA、Cookie、Authorization、邮箱、密码或会话/服务令牌原文；只存 HMAC 摘要到 `visit_visitors`，且该表建议 30 天清理（不阻塞其他日计数长期保留）。
- 原始 IP 仍会按既有模式出现在 `/var/log/retain-gateway-access.log`（既有日志不动）以及新 monitor JSON 日志中；新日志与 main 同权限，不能公开挂载。`$uri` 不含 query。
- `login_events` 只有账号内部 id 和时间，不存凭证；`study_attempts` 已有业务数据不变。
- 管理员身份数据只在 `svc_monitor`：`admin_accounts` 只存登录名/显示名、scrypt 口令哈希和失败/锁定状态，`admin_sessions` 只存随机会话 token 的 SHA-256 摘要及过期/撤销时间；不存口令原文、邮箱或 IP。管理员 cookie 只对 `/admin` 路径发送。
- 密钥 `K_visits` 只进本地秘密配置（绝不提交、不在本文/PR 写值）。

### 2.8 备选与不做

| 备选 | 结论 / 原因 |
|---|---|
| monitor 直接连 `svc_auth`/`svc_srs` | 不做，违反「不跨库、跨服务只 HTTP」红线 |
| 只解析现有 `main` 文本日志 | 不选，字段不可靠且含 query 隐私；登录 200 不代表某个账号成功；拿不到学习 distinct |
| 用 `auth_sessions.created_at` 当登录 | 不选，混入注册和 refresh，不可去重到登录事件 |
| 用 stats-service `/today` 或 SRS 逐用户导出汇总 | 不选，stats 要用户 token 且是个人口径；逐用户导出需枚举全体用户、传明细，扩大隐私面 |
| 直接查 `study_attempts` 不加 index 每 5 分钟聚合 | 不选，当前无全局 created_at 索引，会全表扫描 |
| Prometheus/Grafana/ClickHouse/ELK 新栈 | v1 不选；没有现成部署，新增依赖/服务且需要人维护，指标只有 5 个数 |
| 内存计数、不落库 | 不选，重启/轮转丢历史，无法回看和区分缺失 |
| 浏览器埋点/SDK | v1 不选，需改前端、引入标识与同意问题；网关日志先满足第一版 |
| 仅靠网关判定登录/学习 | 不选，没有账号身份与已接受作答信息 |
| 用现有 auth-service 用户账号或用户 token 登录管理后台 | 不选：违反独立账户要求，容易把普通用户当管理员、管理员权限外溢 |
| 新建独立 admin-service 或接第三方 IdP | MVP 不选：多一个服务/库/部署面；管理员表放 svc_monitor，同进程同源，边界用文档写清 |
| 引入第三方图表库或 CDN | 不选：新增依赖/外网资源；三组图表能用原生 SVG 精确实现 |
| 公网无登录只读 JSON | 不选：会直接泄露运营数据；管理 API 一律管理员会话 |

### 2.9 付费意愿怎么接（不是本稿实现）

上线要评估「愿不愿意付费」，至少还需要一个可直接观察的动作，例如真实发起支付、申请内测/留联系方式、点击确认价格/购买意向按钮。这些当前没有产品页面与接口，不能从访问/登录/学习数推断。后续确定了动作，再补「每日有意向动作的去重人数」及其来源与隐私边界；不能用本稿这三个指标替代。

### 2.10 owner 已确认的口径（2026-12-23）

owner 回复「同意」，并要求「管理后台也上线公网，独立账户体系，不同路由。mvp要做到图表化可视化数据」。owner 的同意覆盖原稿 Q1–Q3、Q5–Q7，以及原设计列出的 auth `login_events`、srs `(created_at,user_id)` 索引和 4 张 `svc_monitor` 表方向；Q4 的回环 JSON 入口被新要求取代，方案见 §2.11。新增的管理员表是新 DDL，随本稿评审，仍未写 migration/baseline。

| # | 已确认 |
|---|---|
| Q1 | 「今天学习了」= 当日 ≥1 条已接受 `study_attempts` 的 distinct `user_id`，**含 `quick_known`**；不另做「完成今日计划」列。 |
| Q2 | `register_users` 单列，不算登录；`login_users` 只算成功密码登录的 distinct 账号。 |
| Q3 | 新开 `svc_monitor` 库 + `svc_monitor` 角色；原稿 4 张指标/采集表方向同意。新增 `admin_accounts` / `admin_sessions` 为本次新要求（§2.11），随设计评审。 |
| Q4 | 原「仅回环 JSON」已撤销：公网 `/admin/` 管理后台、独立管理员账户体系、不同路由、MVP 图表化，见 §2.11。 |
| Q5 | 全站统一 `Asia/Shanghai` 自然日。 |
| Q6 | 访客去重为 IP 当日 HMAC-SHA256 摘要，不存原 IP/query；访客摘要表留 30 天，日聚合长期保留。 |
| Q7 | 本稿不推断付费意愿；使用量不等于付费意愿。 |

### 2.11 公网管理后台（owner 新增要求；MVP 方案，待评审）

目标：运营/运维在公网浏览器登录后，能看到访问、登录、学习三组每日数字与趋势图。它是本设计的一部分（由 `monitor-service` 提供数据、`apps/admin` 展示），不是另起通用 BI，也不向学习用户开放。

#### 2.11.1 入口、部署与路由

- 新前端目录 `apps/admin`（React 19 + Vite 7 + TS，跟 `apps/reader` 同栈），构建产物部署 `/opt/admin`。图表用原生 SVG + CSS，不引第三方图表库或 CDN；无前端埋点。
- monitor-service 仍只监听 `127.0.0.1:8006`；nginx 只增加下列公网路由（`^~` 前缀优先于现有静态扩展名正则，路由顺序须在实现 PR 测到）：

| 公网路径 | 处理 | 认证 |
|---|---|---|
| `/admin` | 308 到 `/admin/` | 公开 |
| `/admin/`、`/admin/assets/*` | `/opt/admin` 静态文件；SPA fallback 到 `/admin/index.html` | 公开（只含静态资源） |
| `POST /admin/api/auth/login` | monitor-service | 公开、限流 |
| `GET /admin/api/auth/me` | monitor-service | 管理员 cookie |
| `POST /admin/api/auth/logout`、`POST /admin/api/auth/change-password` | monitor-service | 管理员 cookie + CSRF |
| `GET /admin/api/metrics/daily` | monitor-service（§2.6） | 管理员 cookie |

- 保持同源，不开 `/admin/api/*` 的 CORS。未登录时不返回任何指标；`/admin/` 静态壳可公开，但 JS 中没有数据或秘密。旧 `GET /monitor/daily` 的回环无鉴权入口不再提供，也不新增 `/admin/api` 之外的通用 `/monitor` 路由。
- **上公网前必须完成 HTTPS**：现有 B-20 的域名/HTTPS 仍未解决。`__Secure-` cookie、Secure 属性、SameSite 与 HSTS 只在 HTTPS 下成立，不能拿开发期 HTTP `:80` 开放管理员登录。证书/域名接入不在本案中私自决定。
- 管理 API 响应 `Cache-Control: no-store`；后台 HTML 不得强缓存，带哈希的 JS/CSS 可长期 immutable 缓存。后台页设置 `CSP default-src 'self'; frame-ancestors 'none'`、`X-Content-Type-Options: nosniff` 等，不加载第三方脚本/字体/图片。

#### 2.11.2 独立管理员身份域和会话

- **边界**：运营管理员不是产品用户。`admin_accounts` / `admin_sessions` 只在 `svc_monitor`，与 `svc_auth.accounts` / `auth_sessions` 无任何关联。用户账号/用户 access token、service token 都不能调用管理员 API；管理员 cookie 也不能调 `/auth/*` 等用户接口。管理员登录不写 `auth.login_events`，不计入 `login_users`。
- 这是对 `docs/core/01` §5 的边界补充：`auth-service` 仍是**用户**账号、会话与 token 的唯一权威；monitor-service 只拥有运营管理员的独立身份域。**实施 PR 必须同步改 `docs/core/01`**，写明两边不互认。
- **`admin_accounts`**（新表）：`id bigserial PK`、`login_name text`（规范化小写、唯一）、`display_name`、`password_hash`、`must_change_password bool`（默认 true）、`failed_login_count`、`locked_until`、`disabled_at`、`created_at`、`last_login_at`。不存邮箱/手机号。
- **`admin_sessions`**（新表）：`id bigserial PK`、`admin_id` FK、`token_hash bytea UNIQUE`（只存 SHA-256，明文 token 只在 cookie 中出现）、`csrf_hash bytea`（只存 CSRF token 摘要）、`created_at`、`expires_at`、`revoked_at`。会话 8 小时绝对过期，不滑动；注销/过期/改密/禁用后撤销。CSRF token 与会话绑定，DB 只存摘要。
- **Cookie**：`__Secure-rtw_admin_session`，`Path=/admin; HttpOnly; Secure; SameSite=Strict`，host-only，无 Domain；仅在 `/admin` 路径发送，不与用户/服务凭证混用。生产必须 HTTPS。
- **账号生命周期**：不开公开注册、忘记密码/重置邮件或管理员管理 API。仅由部署主机上的 `monitor-service admin create|reset-password|disable` 本地 CLI 操作，交互 stdin 读密码（不出现在 argv/env/日志）。初始密码强制改密（`must_change_password`），改密/重置撤销相关会话。MVP 只有一种管理员角色：只读查看聚合指标，不能改数据、不能看用户明细。
- **口令与登录防护**：沿用 auth-service 的 scrypt 参数（n=16384, r=8, p=1）和随机盐，常数时间比较；nginx 为 admin login 加独立按 IP 限流（如 10r/m, burst 5）；服务端按账号连续 5 次失败锁 15 分钟，成功清零，未知账号也做 dummy scrypt，失败统一 401、不透露账号是否存在。不记录原始 IP。

#### 2.11.3 管理员 API

所有响应走 docs/core/02 的统一信封；除 `/admin/api/auth/login` 外的所有 admin API 都要求有效管理员 cookie，缺失/过期返回 401 JSON（不是重定向）。不接受 Authorization 里的用户 token 或 service token。所有登录/注销/改密 POST 都校验同源 `Origin`；logout/change-password 还要 `X-CSRF-Token`；不设跨域 CORS。

- `POST /admin/api/auth/login`：`{login_name,password}`；成功设 cookie 并返回 `{admin:{login_name,display_name},must_change_password,csrf_token,expires_at}`（不含 password_hash / token）；失败统一 401，限流/锁定 429。登录成功后可先进入强制改密。
- `GET /admin/api/auth/me`：返回当前管理员、`must_change_password`、`csrf_token`、`expires_at`；会话无效 401。
- `POST /admin/api/auth/logout`：撤销当前会话并清 cookie。
- `POST /admin/api/auth/change-password`：`{current_password,new_password}`；验证后改 scrypt hash、清 `must_change_password`、撤销其他会话。
- `GET /admin/api/metrics/daily?from=&to=`：只读，返回 §2.6 的 `timezone/from/to/generated_at/days/sources` 结构；`from` / `to` 必填、上海日期闭区间、≤90 天，其他错误走统一信封。
- 不提供 admin 账号 CRUD API、指标写接口、用户明细接口或导出接口。`must_change_password=true` 时只允许 me/logout/change-password，不能读指标。

#### 2.11.4 图表 MVP（`apps/admin`）

- 路由：`/admin/login` 登录页；`/admin/` 总览；`/admin/change-password` 强制/主动改密。登录成功默认跳 `/admin/`（不接受任意外部 next，以免 open redirect）。
- 总览首屏：
  - 顶部「今日至今」五张数字卡：PV、UV、登录人数、注册人数、学习人数；标注 `Asia/Shanghai`、`截至 {last_success_at}` 和「今日为进行中值」。缺失显示「—」，不是 0。
  - 默认 14 天；提供 7 / 14 / 30 天预设与 from/to 日期选择（from≤to≤今天、≤90 天），时间固定上海日。
  - 三组同页、同一日期轴的小图：① 访问趋势：PV / UV 折线；② 登录趋势：登录 / 注册人数分组柱；③ 学习趋势：学习人数柱。计数轴从 0 起，不用双轴，不显示比值/百分比，不把账号数与 UV 相加。
  - 图下「查看数据表」：逐日 5 个计数 + 状态，`<caption>`/表头可读，键盘可达；悬停/聚焦显示精确值，不能只靠颜色编码。
  - 空值：某天某来源为 null 时画断点/空位并写「—」，不画成 0；`sources.*.state` 的 `ok/stale/missing` 放在图上方可读的状态提示，出现 `stale`/`missing` 要警告。API 失败显示可重试错误，不能把旧响应当成功；401 去 `/admin/login`。加载态不把未知数画成 0。
  - 页面响应式（桌面优先，窄屏纵向堆叠，表格可横向滚动）；无外部字体/图片/CDN；不展示或请求任何用户级明细。
  - MVP 不做导出/下载、告警、周期报表、对比/留存/漏斗、多角色权限、客户端分析 SDK。

**§2.11 新增的默认选择（请本次评审确认）**：在 `monitor-service` 内新增独立管理员表而非另建 admin-service；同域 `/admin/` + `/admin/api/*`；CLI 建管理员、无公开注册；8 小时会话；三组图、默认 14 天、7/14/30 天预设。若同意，设计合并后按本稿实施。

## 3. 影响面

| 影响面 | 具体改动（设计批准后才实施） | 边界 / 注意 |
|---|---|---|
| 新服务 | `services/monitor-service/` 代码、README、设计稿；systemd `monitor-service` 只监听 `127.0.0.1:8006` | 只读写自己的日志与自有库；接 auth/srs 只走 HTTP 聚合 |
| 管理前端 | 新 `apps/admin/`（React 19 + Vite 7 + TS），构建部署 `/opt/admin`；登录页、改密页、三组 SVG 图、数据表 | 同源；无第三方 CDN/图表库/分析 SDK；不展示用户级明细 |
| 网关 | `nginx.conf`：`monitor_json` + 同层第二条 access log；`/auth/internal(...)` 403；`/admin`→`/admin/`；`/admin/` 静态 `/opt/admin`；`/admin/api/` 反代 `127.0.0.1:8006`；admin 登录限流/安全头 | 保留 main 日志；新日志不含 query；不新增通用 `/monitor` 路由；`^~` 路由优先于现有正则；公网前须解决 B-20 HTTPS |
| 管理后台身份 | `svc_monitor.admin_accounts` / `admin_sessions`；CLI 建号/改密/禁用；8h cookie 会话；CSRF、失败锁定 | 独立运营身份域；不复用用户 token / auth 用户账号；管理员登录不计 `login_users`；实施时同步 `docs/core/01` §5 边界 |
| auth DB | 新 `svc_auth.login_events`（id/user_id/created_at + `(created_at,user_id)` 索引）；`login` 事务新增插入 | DDL 按 `docs/core/05` §3 登记、owner 同意、migration + baseline（07）+ 临时库回放；不存凭证/IP/邮箱 |
| auth API / scope | `GET /auth/internal/metrics/daily` → `{date, login_users, register_users}`；新 `auth:metrics:read`；只给 monitor service client | 只接受 service token；网关 403；不改 login 其它对外返回/字段 |
| srs DB | `study_attempts` 新 `(created_at,user_id)` 索引（无新表/列） | 同上 DDL 流程，写 baseline 03；不改变 attempts 既有语义/事务 |
| srs API / scope | `GET /srs/internal/metrics/daily` → `{date, users}`；新 `srs:metrics:read` | 只返回聚合；现有 `/internal/study-attempts/export` 不改 |
| 新库 | `svc_monitor` 新库/角色 + baseline（建议 `db/baseline/08-svc_monitor.sql`）+ 6 张表/索引（原 4 指标表 + 2 管理员表） | 不跨库查询；migration 与 baseline 一起提交；临时库回放 |
| 配置/凭据 | 只给 monitor 的 service token 两个新只读 scope；本地 HMAC 密钥；日志只读权限；管理员口令 scrypt；会话/CSRF 随机 token 的摘要 | 不入库密码、不提交；不复用 stats client；PR 正文不写凭据 |
| 文档 | 本设计稿；`docs/core/01` 服务/边界（含管理员独立身份域）；`docs/core/02` 新 admin API + 字段级契约 + scope；`docs/core/03` 新表；`docs/core/05` 服务行/§1.34/B-24；技术栈以各服务 README 为准（历史选型报告已归档，不再回写） | 本 PR 只动设计稿与 `docs/core/05` 台账；字段级契约待批准后补 |
| 不受影响 | `stats-service`、read、word、user、apps/reader、计费/付费流程与现有统计口径 | 不改现有用户界面/查询路径；上线不要求用户改任何东西 |

**数据层顺序**：本稿虽记录 owner 2026-12-23 的「同意」，仍未写 migration/baseline。原设计的数据层按 owner 同意推进；新增 2 张管理员表待设计评审。实现前均须按 `AGENTS.md` §2 / `db/README.md`：在 `docs/core/05` §3 登记、owner 明确同意、migration + baseline、临时库空库回放、确认表数/列差异、快照与删临时库。实现 PR 首行按模板写「依据：`services/monitor-service/design/monitor-service-设计稿.md`」（以实际合并后的路径为准）。

## 4. 回滚

| 阶段 | 回滚动作 |
|---|---|
| 只合入本设计 PR | `git revert` 本文与 `docs/core/05` 的对应修改即可；无数据、代码、配置变动 |
| 只回滚管理后台 | 摘网关 `/admin/` 与 `/admin/api/`、清空 `admin_sessions` 并停用后台；采集可继续；保留管理员表无害 |
| 上线后的应用回滚 | 先摘网关 `/admin/` 与 `/admin/api/`、清空 `admin_sessions`（管理员立即失联）；停 `monitor-service` 并禁用采集；撤销 monitor 的 service token / 两个新 scope；回退 auth、srs 新接口与登录事件写入；**再**撤网关对 `/auth/internal` 的新 deny（必须在接口已不存在后，否则会暴露）与新增 monitor JSON log；原 main 日志/路由始终保留 |
| 数据处理 | 默认**只停写不删表**，保留 `auth.login_events` 与 `svc_monitor` 的聚合历史供回看/重试。只有 owner 明确要求彻底下线、先 `pg_dump` 备份并停服务后才清理 |

彻底卸载的可执行 SQL（仅在完成上一行前提后、由有权限的管理员连接执行；`DROP DATABASE` 不能在事务里）：

```sql
-- 1) 已停 monitor-service；已回滚 auth/srs 的写入与读取代码；已撤销 monitor service client
-- DROP svc_monitor 同时清除 4 张指标表和 admin_accounts/admin_sessions 两张管理员表
DROP TABLE IF EXISTS public.login_events;
DROP INDEX IF EXISTS public.study_attempts_created_user_idx;
DROP DATABASE IF EXISTS svc_monitor;
DROP ROLE IF EXISTS svc_monitor;
```

这些 SQL 同时是回滚验收对象：实现阶段只在一次性临时库演练，不能在生产直接执行。若只回滚应用，不执行它们；保留新表不影响旧代码。

## 5. 验收（实现 PR 的验收前置；本条设计 PR 只验文档）

| # | 验收场景 | 通过标准 |
|---|---|---|
| D1 | 设计 PR 范围 | 仅设计稿与 `docs/core/05` 台账；无源码、migration、baseline、seed、部署脚本；`git diff --name-only` 可核。相对链接检查 0 断链；自查无口令/公网 IP/主机名 |
| D2 | 文档与事实一致 | 本文引用的 auth 会话/学习表/网关现状与基线实现一致；§2.10 已确认项写成已确认，§2.11 新增默认选择明确待评审 |
| D3 | 管理后台设计覆盖 | 入口/路由、独立管理员身份与会话、CSRF/HTTPS、建号/改密/禁用、三组图、缺失/stale/missing、验收均可追溯；和 §2.10 已确认项不矛盾 |
| V1 | 页面访问分类 | 同一 IP 两次 HTML GET 200 → PV=2、UV=1；再夹 JSON API、JS/CSS/图片、404、HEAD、302 → 都不变；200/304 HTML 按规则计，304 的 Content-Type 实测有效 |
| V2 | 时区边界 | 上海日 d 的 23:59:59 与 d+1 00:00:00 分别进入各自日期桶（含 time_iso8601 偏移解析）；不用固定 +8 硬编码 |
| V3 | 重启/轮转/坏行 | 读一半/提交前崩溃重启不双计；轮转读全旧尾再进新文件；坏 JSON 不静默跳过也不推进 cursor；重复重放同一区间计数不变 |
| V4 | 隐私 | monitor DB/响应无原始 IP、query、Cookie、Authorization、UA、邮箱、密码或 token 原文；管理员会话/CSRF 只存摘要；新日志只有 `$uri` 无 `$request_uri`；`visit_visitors` 是摘要，过期清理生效 |
| A1 | 登录去重 | 同账号同一天两次成功密码登录 → `login_users` 1；另一账号 → 2；失败/锁定/refresh/logout 不增加；注册只增 `register_users`；会话事务回滚则无事件 |
| A2 | 登录日期与接口 | 上海日边界、from/to 含端点、无数据日期返回 0；非法参数/超过 90 天 400；缺 scope 403；不返回任何账号明细 |
| S1 | 学习去重 | 同账号多条 `first_recall`/`review`/`quick_known` 只算 1；不同账号累加；`review_record_id IS NULL` 的 pending attempt 也算；无 attempt 的成功日期是 0；上海日界正确 |
| S2 | 学习接口 | 同上日期/参数/scope 与错误信封；聚合查询使用新索引，有 EXPLAIN 证据；不因 `study_plans.local_date` 误算 |
| M1 | 定时采集 | 成功读两个接口与日志后，`daily_metrics` 一日一行且数字和上游一致；跨日、重启后旧值保留；重复 upsert 幂等 |
| M2 | 失败不降级为 0 | 断开 auth 或 srs：保留上次成功值，`sources.state` = stale 且有 last_success_at；从未成功为 `missing` 且字段 null；日志读失败不写 0 |
| M3 | 入口与隔离 | monitor-service 仅监听 127.0.0.1:8006；网关无通用 `/monitor` 路由（404）；`/auth/internal/metrics/daily`、`/srs/internal/metrics/daily` 从网关 403；用 user token/service token 调内部接口 401/403；未登录调用 `/admin/api/metrics/daily` 返回 401，管理员登录后 200 |
| M4 | 查询契约 | 经管理员 session 的 `GET /admin/api/metrics/daily`：逐日齐全、from/to 闭区间、≤90 天；`generated_at` 为 UTC 毫秒；非法输入统一 400；DB 不可用是 5xx，不是成功空数组 |
| U1 | 管理后台入口与路由 | `/admin` 308 到 `/admin/`；SPA 可载入；未登录 `/admin/api/metrics/daily` 401（不是空数组）；登录后 200；网关无通用 `/monitor` 路由；静态资源无数据或秘密；不与其他 `/app/` `/reader/` 冲突 |
| U2 | 独立管理员身份域 | `admin_accounts`/`admin_sessions` 只在 svc_monitor；用户邮箱/密码或 user token、service token 都不能登录/调 admin API；admin cookie 不能访问 `/auth/*` 等用户接口；管理员登录不写 login_events、不计 login_users；无公开注册/邮箱找回路由 |
| U3 | 管理员账号与会话 | CLI 建号/改密/禁用经 stdin 读密码，不在 argv/env/日志出现；首次必须改密；scrypt；会话 token 只存 SHA-256；cookie `__Secure-rtw_admin_session` 具备 Secure/HttpOnly/SameSite=Strict/Path=/admin；8h 过期、logout 后旧 cookie 401；改密/禁用撤销会话 |
| U4 | 登录防护与浏览器安全 | 连续 5 次失败锁 15 分钟，成功清零；未知账号走 dummy scrypt、统一 401；nginx admin login 限流 429；跨源或无 `X-CSRF-Token` 的 POST 被拒；无 CORS；API `no-store`；CSP/frame-ancestors 生效；无 HTTPS 不启用后台 |
| U5 | 图表 MVP | 默认 14 天；7/14/30 天与自选日期可用（from≤to≤今天、≤90 天）；顶部 5 个「今日至今」数字 + 三张图（PV/UV 折线、登录/注册分组柱、学习柱）与 API 一致且零基线；null 显示 — 或断点而非 0；stale/missing 可见；数据表键盘可读；401 去登录、错误可重试；无转化率/付费推断/用户明细 |
| DB1 | migration / baseline 回放 | 按 `db/README.md` 建临时空库回放 baseline + migration，表/列/索引数匹配；旧库升级无数据损坏；快照后删除临时库；未在生产擅执行 |
| DB2 | 回滚演练 | 临时库执行 §4 SQL 后新对象已除，原业务表数据未被改；不跑在生产；只回滚应用时新表留存不影响旧接口 |
| E1 | 不越界 | 未改 stats 的接口与口径、未改业务学习/登录响应、未把 UV 与账号数合成转化率、无付费意愿推断 |

自查：[x] 只文档与进度台账 ｜ [x] §0–§5 齐全 ｜ [x] 影响面/回滚/验收齐 ｜ [x] 相对链接可达 ｜ [x] 不含口令/公网 IP/主机名/密钥。
