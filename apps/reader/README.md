# Retain Reader（apps/reader）

独立前端 SPA，实现 [阅读画布与 LLM 语法拆分设计稿](../../docs/21-阅读画布与LLM语法拆分设计稿.md) 与 [实施设计稿](../../docs/22-阅读画布与语法拆分实施设计稿.md) 的阅读画布部分。技术栈为 React 19、TypeScript、Vite 7；只使用原生 History API，不引入画布引擎或状态管理库。

## 本地运行

要求 Node.js >= 22.12。在 `apps/reader` 下执行：

```powershell
npm ci
npm run dev
```

打开 `http://127.0.0.1:5174/reader/`。开发服务器会把 `/read/`、`/auth/` 同源代理到现有服务，默认分别是 `http://127.0.0.1:3003`、`http://127.0.0.1:8001`；可用环境变量 `READER_DEV_READ_TARGET`、`READER_DEV_AUTH_TARGET` 覆盖。代理键带尾部斜杠，避免把 SPA 自己的 `/reader/` 误匹配到 `/read` 代理。

没有会话时 `/reader/` 会进入 `/reader/login?next=...`。最小登录页调用现有 `POST /auth/login`，并把 `access_token` 和用户摘要存入当前标签页的 `sessionStorage`（键见下）；没有内置账号、固定 token 或读取构建时 token 的逻辑。已有登录入口可在同一标签页把这两个键交接给本应用。`sessionStorage` 关闭标签页即失效。

* token：`retain_reader.access_token`
* 用户摘要：`retain_reader.user`

## 路由与功能

* `/reader/`：文章列表，展示标题、等级、词数、可读性、已画布标记，可筛选/排序/分页，点击回到阅读器。
* `/reader/articles/:article_uid`：完整阅读器。正文、L1 画布和 L2 语法三路 GET 并行、各自加载；语法 GET 失败只影响语法区，不阻塞正文/L1。不会自动 parse。
* `/reader/articles/:article_uid?view=article`：纯文章视图（供布局调试）。从完整阅读器的「纯文章视图」入口进入，也可直接带 query 打开；只加载文章 GET，不加载 L0 画布、L1 标注、L2 语法或工具台，也不显示全局 AppHeader。保留文章标题、元信息、作者、正文与顶部阅读进度，顶栏提供返回完整阅读器的入口。它不是 [阅读页重设计](../../docs/29-阅读页重设计-单图拆句与点词即查.md) 的完整三栏 / 单图拆句实现。
* 正文 L0 是真实 DOM 文本：`[data-para]` → `[data-sentence]` → `[data-l0-body]`。原生 Selection 同句扩成整句、同段多句扩成整段，跨段只提示；POST 的 `text` 从正文锚点原样重建（不 trim、不补空格）。
* L2：用户显式点「拆分语法」才发起 `POST /grammar/parse`，本轮请求中按钮禁用并显示「拆分中…」；本地校验 1–2000 字符，30 秒超时 Abort。成功整层替换；失败保留旧语法层/翻译卡并显示可重试。删除走 `DELETE /grammar/items/:item_id`，成功后清除选中项、标签高亮与对应 overlay。翻译卡带「AI 生成」标记；标签是高对比度文字 chip 而非仅颜色；点击标签高亮其原文范围（按 anchor 起点逐句映射，支持跨句）。`stale_item_count > 0` 只显示「旧拆分已失效，请重新拆分」，不显示失效标签。
* L1：文本选区高亮标注的创建、选择、删除、标注列表；还有视图缩放/平移与显隐开关。自动保存使用 `PUT /read/articles/:uid/canvas`，载荷严格为 `{base_version, annotations, view_state}`，本地保留 draft/base_version，800ms 防抖，且同一时刻至多一个 PUT 在途。409 会暂停自动保存并保留本地草稿，用户必须二选一：「载入服务端版本（丢弃本地）」或「明确以本地覆盖」（用 409 响应 data 的 `canvas_version` 作为下一次 base_version）。撤销/重做保存标注与视图的快照；加载服务端版本或明确覆盖成功后清空历史。L1/L2 默认都显示、可独立显隐；任何 L2 操作不会改 canvas_version 或发 canvas PUT。
* 既有 `highlight` / `underline` / `circle` / `note` / `connector` / `pen` annotation 可按现有 canvas 契约只读渲染；未知类型不参与渲染但原样保留在自动保存载荷中。当前交互编辑范围限于文本高亮标注。

认证由 `SessionProvider` / `useSession` 负责；所有带鉴权的读请求通过 `useApi` 注入 `Authorization: Bearer <token>`，统一 401 处理会清除会话并回到登录页。底层同源 `fetch` 在 `src/api.ts`；不会调用任何 LLM。

## 测试

```powershell
npm test                 # Vitest + Testing Library（jsdom）
npm run typecheck
npm run build            # tsc --noEmit && vite build
```

Vitest 覆盖 anchor 纯函数、Selection 归一化、label 跨句映射、长度/错误、canvas 409 状态机、语法 GET 独立失败、parse 单飞/失败保留旧层/超时、stale 与 AI 文案、DELETE 清除、选中/401、纯文章视图的路由解析、鉴权与加载/失败重试等。

真实浏览器测试：

```powershell
npm run test:e2e
# 若本机只有 Edge：
$env:PLAYWRIGHT_CHANNEL = 'msedge'
npm run test:e2e
```

Playwright 默认先 build 再 preview 在 `http://127.0.0.1:4173`，用真实浏览器验证：最小登录与原生 History 无整页刷新、鼠标选区扩整句/整段、拆分中禁用、失败保留旧层与重试、重开后数据保留、L2 不发 canvas PUT，以及缩放/改窗口/字体改变后 SVG overlay 与原生 Range 的几何对齐、409 两动作。纯文章视图另有独立用例，覆盖只发一次文章 GET、不渲染完整阅读器外框、布局与七种视口宽度无横向溢出、完整阅读器与纯文章视图互相切换。E2E 用 `page.route` 提供模拟的 `/read/` 与 `/auth/login` 响应（假 token 只在 `e2e/mockBackend.ts`），不依赖后端、不调用真实 LLM。已有外部联调环境时可设置 `READER_E2E_BASE_URL` 跳过自动 build/preview。

## 构建与部署交接

```powershell
npm run build
```

产物在 `apps/reader/dist/`，资源基路径为 `/reader/`。网关需：

* 静态托管 `/reader/`，history fallback 到 `/reader/index.html`；`/reader/assets/` 可长缓存，`index.html` 不缓存。当前 `deploy/gateway/nginx.conf` 已采用 `root /opt`，因此把 `dist/` 内容部署到 `/opt/reader/`（包括 `index.html` 与 `assets/`），不要再套一层 `dist/`。
* `/read/` 与 `/auth/` 反代现有服务。`/read/` 前缀和 `/reader/` 不冲突；不要把 `/read` 写成会匹配 `/reader/` 的前缀代理（开发服务器同理）。
* `POST /read/articles/:uid/grammar/parse` 前端最多等 30 秒；网关的 `/read/` `proxy_read_timeout` 应至少覆盖到 30 秒以上（例如 40 秒），否则可能先返回 504 而看不到前端的 30 秒可重试错误。

工程文档索引 [docs/工程README.md](../../docs/工程README.md) 已指向本目录。
