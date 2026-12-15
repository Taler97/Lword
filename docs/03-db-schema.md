# 03 · 数据表设计

> 6 个服务 = 6 个独立库。无跨库外键、无跨库 JOIN。服务间数据关联靠 `user_id` / `word_id` 等业务 ID，通过接口传递。

## 0. 全局约定

- 主键全部 `bigint` 自增（内部用），对外暴露 `string_id`（如 `w_00000042`），防枚举爬虫
- 所有表带 `created_at`、`updated_at`（`timestamp`）
- 软删除用 `deleted_at`（`timestamp`，可空），唯一索引带 `deleted_at IS NULL` 条件
- 时间列统一存 UTC

---

## 1. svc_user（用户服务库）

### 1.1 users
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| user_uid | varchar(32) UNIQUE | 对外 ID，如 `u_000001` |
| email | varchar(128) UNIQUE | |
| password_hash | varchar(255) | |
| nickname | varchar(64) | |
| created_at / updated_at | timestamp | |

索引：`uk_email`、`uk_user_uid`。

### 1.2 user_settings（一对一）
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| user_id | bigint UNIQUE | |
| daily_new_words | int | 默认 20，范围 5–50 |
| current_book_id | bigint | 当前词书 |
| auto_popup_discern | bool | 默认 true |
| hint_enabled | bool | 默认 true |
| fsrs_model_kind | varchar(16) | universal / personalized |
| created_at / updated_at | timestamp | |

---

## 2. svc_word（单词服务库）

### 2.1 words
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| word_uid | varchar(32) UNIQUE | 对外 ID `w_xxxxxxxx` |
| lemma | varchar(128) | 词元（归一后的标准拼写） |
| phonetic_uk / phonetic_us | varchar(64) | |
| audio_url | varchar(255) | |
| pos | varchar(32) | 词性 |
| gloss_zh | text | 中文释义 |
| gloss_en | text | 英文释义 |
| freq_band | tinyint | 1 高频 / 2 中频 / 3 低频 |
| created_at / updated_at | timestamp | |

索引：`uk_lemma`（词元唯一）、`idx_freq_band`。

### 2.2 word_inflections（词形变化，支持词元归一）
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| word_id | bigint | 指向 words.id |
| form | varchar(128) | 变形拼写，如 running |
| form_type | varchar(32) | plural/past/past_participle/present_participle/comparative… |
| is_lemma | bool | 是否词元本身 |

索引：`idx_form`（**核心**：`running` → 反查 lemma，O(1)）、`idx_word_id`。

### 2.3 word_relations
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| word_id | bigint | 主词 |
| related_word_id | bigint | 关联词 |
| relation_type | varchar(16) | synonym/antonym/lookalike/derivative |
| diff_tag | varchar(32) | 差异标签（八类之一） |
| diff_note | varchar(200) | 差异说明 ≤40 字，存 200 防溢出 |
| example_pair_id | bigint | 对比例句（可空） |
| weight | int | 展示排序权重 |
| audit_status | varchar(16) | pending/approved/rejected |
| created_at / updated_at | timestamp | |

索引：`idx_word_type` (word_id, relation_type)、`uk_word_related_type` (word_id, related_word_id, relation_type)。

### 2.4 word_examples
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| word_id | bigint | |
| sentence_en | text | |
| sentence_zh | text | |
| source | varchar(64) | 来源 |
| audio_url | varchar(255) | |
| is_pair | bool | 是否对比例句 |
| created_at | timestamp | |

索引：`idx_word_id`。

---

## 3. svc_srs（学习复习服务库）—— 心脏

### 3.1 books / book_words / user_books
- `books`：词书元信息（name、description、total_count、category、difficulty）
- `book_words`：词书-词绑定（book_id, word_id, freq_band），索引 `(book_id, freq_band)`、`uk_book_word`
- `user_books`：用户加入的词书（user_id, book_id, is_current, progress），索引 `(user_id, is_current)`

### 3.2 daily_draws / daily_draw_words（每日抽词快照）
- `daily_draws`：user_id + draw_date（唯一），状态
- `daily_draw_words`：draw_id, word_id, freq_band, status（pending/learned/skipped）
- 作用：跨天去重、断点续学、今日任务可解释

### 3.3 learning_states（用户 × 单词，每词一行）—— 调度核心
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| user_id | bigint | |
| word_id | bigint | |
| mastery | varchar(16) | new/learning/familiar/mastered（展示用） |
| stability | double | FSRS 稳定度（天） |
| difficulty | double | FSRS 难度 |
| retrievability | double | 保留率 |
| next_review_at | timestamp | **下次复习时间，队列表扫描此字段** |
| last_reviewed_at | timestamp | |
| consecutive_correct_no_hint | int | 连续无提示答对 |
| total_hints | int | 累计提示次数 |
| last_result | varchar(16) | again/hard/good/easy |
| lapses | int | 忘记次数 |
| created_at / updated_at | timestamp | |

索引：`uk_user_word` (user_id, word_id)、`idx_user_next_review` (user_id, next_review_at) —— **复习队列扫描走这个索引**。

### 3.4 review_records（每次评分一条）
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| user_id | bigint | |
| word_id | bigint | |
| rating | varchar(16) | again/hard/good/easy |
| hint_level | varchar(8) | none/l1/l2/l3 |
| interval_before | int | 评分前间隔（天） |
| interval_after | int | 评分后间隔 |
| stability_before / stability_after | double | |
| model_kind | varchar(16) | universal/personalized |
| reviewed_at | timestamp | |
| created_at | timestamp | |

索引：`idx_user_word_time` (user_id, word_id, reviewed_at)、`idx_user_time` (user_id, reviewed_at) —— 训练导出走这个。

### 3.5 new_word_records（新词自评）
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| user_id | bigint | |
| word_id | bigint | |
| self_eval | varchar(16) | unknown/vague/known |
| created_at | timestamp | |

### 3.6 sessions（断点续学）
| 列 | 类型 | 说明 |
|---|---|---|
| session_uid | varchar(32) PK | |
| user_id | bigint | |
| kind | varchar(16) | new/review |
| word_ids | json | 剩余词 ID 列表 |
| cursor | int | 进度游标 |
| expires_at | timestamp | |

### 3.7 notebook_entries（生词本）
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| user_id | bigint | |
| word_id | bigint | |
| source | varchar(16) | srs/reading/manual |
| added_at | timestamp | |
| removed_at | timestamp | 可空，软删 |

索引：`uk_user_word_active` (user_id, word_id, removed_at)。

---

## 4. svc_train（训练中心库）

### 4.1 fsrs_params_universal（P0，预置一套通用参数）
配置表：`param_set jsonb`（FSRS 权重数组 + desired_retention 等，见 [seeds/01](../seeds/01_fsrs_params_universal.sql)）、`version`、`enabled_at`。

**参数是数据，不是代码常量**。换参数集 = 插入 `version + 1` 的新行，不覆盖旧行；`enabled_at` 即生效时间。
权威源与写者规则见 [07-fsrs-architecture.md](07-fsrs-architecture.md) §4。

### 4.2 training_tasks（P2）
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| user_id | bigint | |
| review_count / word_count / span_days | int | 训练时数据量 |
| status | varchar(16) | pending/running/done/failed |
| started_at / finished_at | timestamp | |
| holdout_rmse | double | 留出集预测误差 |
| baseline_rmse | double | 通用参数误差 |
| created_at | timestamp | |

### 4.3 user_fsrs_models（P2）
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| user_id | bigint UNIQUE | 每用户一套 |
| weights | json | 个性化权重 |
| is_active | bool | 是否启用 |
| trained_at | timestamp | |
| created_at / updated_at | timestamp | |

> **已知缺口（B-9）**：缺 `training_task_id` 和 `algorithm_version`。当前只能靠 `trained_at` 与 `training_tasks` 的时间近似匹配，无法精确回答"这版模型来自哪次训练"。
> 补列需要一次 migration，见 [db/README.md](../db/README.md)。

---

## 5. svc_read（阅读服务库）

### 5.1 articles
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| article_uid | varchar(32) UNIQUE | |
| title | varchar(255) | |
| body_json | json | 段落→句子→词 token（预切分，标注 range 引用此结构） |
| word_count | int | |
| lemma_index | json | 词元→出现位置（算生词率用，可预计算） |
| level | varchar(16) | easy/moderate/challenging/hard |
| source | varchar(64) | builtin/imported |
| author | varchar(255) | 署名（作者/机构），可空 |
| source_url | text | 原始出处链接，可空 |
| license | varchar(64) | 许可标识（如 public-domain-us / CC-BY-SA-4.0），可空 |
| created_at / updated_at | timestamp | |

### 5.2 user_article_canvases（用户 × 文章，整列 JSON 覆盖写）
| 列 | 类型 | 说明 |
|---|---|---|
| id | bigint PK | |
| user_id | bigint | |
| article_id | bigint | |
| canvas_version | int | 乐观锁 |
| annotations | json | 全部标注（高亮/便签/连线/画笔） |
| view_state | json | 画布视图（缩放、平移） |
| updated_at | timestamp | |

索引：`uk_user_article` (user_id, article_id)。

### 5.3 reading_logs（P1，阅读行为埋点）
article_id, user_id, started_at, finished_at, lookup_count, new_word_rate_snapshot。

### 5.4 sentence_parse_cache（P2）
article_id, sentence_idx, parse_json, parsed_at —— LLM 拆分按句缓存。

---

## 6. svc_stats（统计服务库，只存聚合快照）

### 6.1 daily_snapshots（P0，每日定时聚合）
user_id, snapshot_date, new_learned, reviewed_count, correct_rate, study_minutes, streak_days, reading_count, avg_new_word_rate。

索引：`uk_user_date` (user_id, snapshot_date)。

### 6.2 review_forecast（P1，未来 7 天到期量，可实时算也可快照）
### 6.3 model_effect_comparison（P2）

---

## 7. P0 必须建的 19 张表

svc_user: users, user_settings
svc_word: words, word_inflections, word_examples, word_relations
svc_srs: books, book_words, user_books, daily_draws, daily_draw_words, learning_states, review_records, new_word_records, sessions, notebook_entries
svc_train: fsrs_params_universal
svc_read: articles, user_article_canvases, reading_logs, sentence_parse_cache
svc_stats: daily_snapshots

## 8. 索引性能注意事项

- `learning_states.idx_user_next_review`：复习队列高频扫描，必须命中；数据量大后按 user_id 分库分表
- `word_inflections.idx_form`：阅读每篇文章都要词元归一，命中决定生词率计算速度
- `review_records`：训练导出走时间范围扫描，`idx_user_time` 覆盖
- 所有对外查询走 `string_id`，内部 JOIN 走 bigint 主键
