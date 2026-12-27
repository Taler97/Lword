# 17 · WordNet 例句与关系装载

> 状态：**已执行**（2026-12-14 17:38 CST）。
> 数据源：**WordNet 3.0**（Princeton WordNet Database）。
> 源文件：NLTK `wordnet.zip`（内含 Princeton WordNet 3.0 数据库），SHA256 `CBDA5EA6EEF7F36A97A43D4A75F85E07FCCBB4F23657D27B4CCBC93E2646AB59`。
> 脚本：[build_wordnet.py](../../seeds/build_wordnet.py)、[load_wordnet.sql](../../seeds/load_wordnet.sql)。

## 1. 决策

### 1.1 只处理现有词池

- 只保留已经在 `svc_word.words` 里的 17,178 个 `word_uid`；
- WordNet lemma 的 `_` 换成空格并转小写，按 `words.lemma` 匹配；
- 映射不到的 WordNet 词直接跳过，不新增词。

### 1.2 `word_examples`：词级例句

- 取 WordNet synset gloss 中双引号内的例句；
- 同一 synset 的每个在词池内的 lemma 都挂这些例句；
- `sense_no = NULL`（词级，不绑定到 ECDICT 义项编号）；
- `source='wordnet'`、`sentence_zh=NULL`、`is_pair=false`、`audio_url=NULL`；
- 同一 `(word_id, sentence_en)` 去重；重复执行不重复插入。

### 1.3 `word_relations`：同义/反义

- 同义：同一 synset 内、都在词池里的 lemma 两两配对；
- 反义：WordNet `!` 指针，按 source/target 词索引解析；
- 对称关系入库前规范化为 `LEAST(word_id, related_word_id)` / `GREATEST(...)`，保证 `word_id < related_word_id`；
- `source='wordnet'`、`confidence=0.90`、`audit_status='approved'`、`weight=0`；
- 去重后写入；`ON CONFLICT DO NOTHING` 防重复；
- 暂不做 `lookalike` 关系，暂不绑定 `example_pair_id`。

### 1.4 署名

- WordNet 3.0 使用 **Princeton WordNet License**（宽松许可，需保留版权/许可声明）；
- 当前 `word_examples.source` / `word_relations.source` 已记为 `wordnet`；
- 产品对外署名、LICENSE/NOTICE 说明按用户要求**后期补**，本次不阻塞数据装载。

## 2. 实际结果

| 表 | 行数 |
|---|---:|
| `svc_word.word_examples` | **56,305** |
| `svc_word.word_relations` | **21,723** |
| 有例句的词 | **11,024** |
| 同义关系 | 20,805 |
| 反义关系 | 918 |
| `svc_word.morphemes` | 0 |

> 上表只统计 WordNet。后续 Tatoeba 又补了 15,129 条例句，当前 `word_examples` 总数为 **71,434**，覆盖 16,417 词；见 [18-Tatoeba例句补充.md](18-Tatoeba例句补充.md)。`word_relations` 未动。

验收：

- `word_relations.word_id < related_word_id`：0 条违规；
- `word_examples` 重复 `(word_id, sentence_en)`：0；
- `word_relations` 重复 `(word_id, related_word_id, relation_type)`：0；
- 无孤儿 `word_id` / `related_word_id`；
- 无空 `sentence_en`；
- `word_examples` / `word_relations` 全部 `source='wordnet'`；
- `svc_srs.user_words` 仍为 0；`svc_user.users` 仍为 1；
- 装载前快照：`/root/backup/pre_wordnet_svc_word_20261214173836.dump`。

## 3. 已知限制

1. **例句是词级，不是义项级**：`sense_no=NULL`，卡片暂按词展示；后续可做义项对齐。
2. **没有中文**：`sentence_zh` 为空；需要中文时再接 OpenSubtitles/LLM 翻译，另记来源。
3. **WordNet 例句偏短/偏短语**：有些是片段式例句，不是完整场景句；已尽量保留，人工抽检时可删质量差的。
4. **关系未人工逐条审核**：`audit_status='approved'` 表示来源为 WordNet 直出，不代表人工审核过；后续抽检时再调整。
5. **`lookalike` 未做**：形近关系仍为空。
6. **署名未加**：WordNet 许可声明/产品署名按用户要求后期处理，代码和 `source` 字段已留痕。

## 4. 变更记录

| 日期 | 内容 |
|---|---|
| 2026-12-14 | 首次装载 WordNet 3.0：56,305 条例句、20,805 条同义、918 条反义；词根/形近/中文例句未做 |
