# read-service

文章库、阅读前分析、画布标注、生词率计算。

## 技术栈

**待定。** 由本服务负责人选型，定下来写在这里：语言与框架、DB 访问层、迁移工具。

## 职责
- 文章库（内置分级 + P1 用户导入）
- 阅读前报告：总词数、生词率徽章、生词预览、一键加生词本
- 生词率计算（词元去重口径）：调 word 归一 + 调 srs 查学习状态
- 画布阅读器：标注工具集（高亮/下划线/圈选/便签/连线/画笔）、缩放平移、自动保存、隐藏标注
- 划词查询
- P1：句子/短语翻译；P2：LLM 单句语法拆分

## 不做
- 不生产或修改词条（复用 word-service）
- 不影响复习调度、不存 FSRS 数据
- **绝对不能**直接写 srs 的表——加生词本走 `srs-service` 公开接口

## 接口
见 [docs/02-api-contract.md](../../docs/02-api-contract.md) 第 6 节。前缀 `/read`。

## 自有库
`svc_read`：`articles`、`user_article_canvases`。详见 [docs/03-db-schema.md](../../docs/03-db-schema.md) 第 5 节。

**关键设计**：`articles.body_json` 预切好段落→句子→词 token，画布标注的 `range` 引用 `para_idx + char_start/end`，不存像素坐标，跨设备缩放仍能定位原文。`user_article_canvases` 整列 JSON 覆盖写，用 `canvas_version` 乐观锁。

## P0 交付
- 文章库 + 详情
- 阅读前报告（生词率）
- 画布 GET/PUT（完整工具集、乐观锁、自动保存、隐藏标注）
- 划词查询
- 小屏浏览器降级为单页阅读 + 侧边批注
