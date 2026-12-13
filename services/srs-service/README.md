# srs-service

词书、分层随机抽词、学习/复习会话、FSRS 调度、生词本。用户每天打开 App 看到的主流程。

## 技术栈

**待定。** 由本服务负责人选型，定下来写在这里：语言与框架、DB 访问层、迁移工具。

## 职责
- 词书管理与切换（同一时间一本当前词书）
- 分层随机抽词（高频 5 / 中频 3 / 低频 2，层内随机、跨天去重、层抽空顺延）
- 新词学习会话 + 自评三档（不认识/模糊/认识 → again/hard/good）
- 复习会话 + 四档评分（忘记/困难/良好/简单），调 train 算下次间隔
- 今日任务编排：昨日未通过 → 今日到期 → 今日新词
- 断点续学
- 生词本（自动收集 + 手动）
- 连续天数、今日结算

## 不做
- **绝对不能**实现 FSRS 公式，必须调 `train-service.compute`；compute 不可用时**降级**（不推进间隔、次日重试），见 [07](../../docs/07-fsrs-architecture.md) §7
- 不存词条正文（调 word-service 取）
- 不做文章相关的事

## 接口
见 [docs/02-api-contract.md](../../docs/02-api-contract.md) 第 4 节。前缀 `/srs`。

## 自有库
`svc_srs`：`books`、`book_words`、`user_books`、`daily_draws`、`daily_draw_words`、`learning_states`、`review_records`、`new_word_records`、`sessions`、`notebook_entries`。详见 [docs/03-db-schema.md](../../docs/03-db-schema.md) 第 3 节。

**核心表**：`learning_states`（每用户每词一行，复习队列扫 `idx_user_next_review`）；`review_records`（训练导出源）。

## P0 交付
- 词书管理、分层抽词
- 学习 / 复习会话 + 提交
- 调 train.compute 算间隔
- 断点续学、生词本、连续天数
- 内部接口：批量查学习状态（给 read 判定生词）、导出复习记录（给 train）
