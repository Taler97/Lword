# 18 · Tatoeba 例句补充

> 状态：**已执行**（2026-12-14 18:06 CST）。
> 数据源：Tatoeba 导出 `eng_sentences` + `cmn_sentences` + `eng-cmn_links`（2026-12-12 版本）。
> 许可证：**CC-BY 2.0 FR**，署名后期补。
> 脚本：[build_tatoeba.py](../../seeds/build_tatoeba.py)、[load_tatoeba.sql](../../seeds/load_tatoeba.sql)。

## 1. 边界：Tatoeba 只能补例句

**Tatoeba 是句子/翻译语料，不提供同义/反义关系。** 所以这次：

- `word_examples`：补；
- `word_relations`：**不动**，仍是 WordNet 的 21,723 条；
- 如果还要补关系，应该另接 Open English WordNet / 其他关系源，不能从 Tatoeba 推。

## 2. 决策

### 2.1 只补没有 WordNet 例句的词

- 先从 `svc_word` 导出“`word_examples` 里没有行”的词：6,154 个；
- Tatoeba 只为这些词找例句，避免和已有 56,305 条 WordNet 例句重复；
- 不覆盖、不修改 WordNet 行。

### 2.2 选句规则

- 只取 `eng_sentences` 中 5–30 个 token 的完整句；
- 跳过 URL、邮箱、hashtag 等；
- 用 `words.form_index` 做 token 匹配（lemma + 所有词形）；
- 过滤 `a` / `the` / `of` 等停用词，避免为功能词抓一堆无意义句子；
- 每个词最多 **3 条**；
- 优先级：有中文翻译 > 长度接近 10 个 token > 更短；
- `sentence_zh` 取 `eng-cmn_links` 对应中文句；
- `sense_no=NULL`（词级），不做义项对齐；
- `source='tatoeba'`，`is_pair` 表示是否有中文。

### 2.3 去重与幂等

- 同 `(word_id, sentence_en)` 不重复插入；
- 重复执行 `load_tatoeba.sql`：`INSERT 0 0`。

## 3. 实际结果

| 项 | 结果 |
|---|---:|
| Tatoeba 新增例句 | **15,129** |
| 覆盖的原缺口词 | **5,393 / 6,154** |
| 有中文翻译的例句 | **5,020** |
| 有中文的词 | **2,338** |
| 仍无例句的词 | **761** |
| 当前 `word_examples` 总数 | **71,434** |
| 当前有例句的词 | **16,417 / 17,178** |
| `word_relations` | 21,723（未动） |

当前例句覆盖：

- WordNet：56,305 条，覆盖 11,024 词；
- Tatoeba：15,129 条，覆盖 5,393 词；
- 合计：71,434 条，覆盖 16,417 词；
- 仍缺例句：761 词（主要是低频/专名/短语，或 Tatoeba 没有合适句）。

示例：

```
pizza       How many different kinds of pizzas are on the menu?
            菜單上有多少種比薩？
pizza       I used to eat pizza, but now I don't.
            我以前吃披萨，但现在不了。
serendipity By serendipity, I ran into Tom and Mary in Boston.
```

## 4. 验收

- `word_examples` 无重复 `(word_id, sentence_en)`：0；
- Tatoeba 新增全部 `source='tatoeba'`；
- 有中文的例句 `sentence_zh` 非空且 `is_pair=true`：5,020；
- `word_relations` 仍为 21,723；
- `svc_srs.user_words` / `svc_user.users` 未被改动；
- 装载前快照：`/root/backup/pre_tatoeba_svc_word_20261214180650.dump`；
- Tatoeba 源文件 SHA256：
  - `eng_sentences.tsv.bz2` `95f3a21d112ecd4a90f5169120054607165fc3c8444f3247a92e6e4a3eb67272`
  - `cmn_sentences.tsv.bz2` `1cd5a2b08087461ca741ebc99241356d48991a667c73f67333e988426245ed7a`
  - `eng-cmn_links.tsv.bz2` `6b125b8b7383f210379c89e76cdd10aa4ada3b05e89348cdbaf774d58bfe079c`

## 5. 已知限制

1. **关系没补**：Tatoeba 不提供同义/反义；`word_relations` 仍是 WordNet 的 21,723 条，6,073 词没有关系。
2. **中文质量不均**：Tatoeba 译文有繁简混用、口语化、个别不自然；需要抽检。
3. **没有义项对齐**：所有 Tatoeba 例句 `sense_no=NULL`。
4. **每词最多 3 条**：是覆盖率与质量的折中；高频词后续可再补。
5. **仍有 761 词无例句**：多为低频、专名、短语，或 Tatoeba 没有匹配句。
6. **署名未加**：Tatoeba CC-BY 2.0 FR 的署名/许可说明后期补。

## 6. 变更记录

| 日期 | 内容 |
|---|---|
| 2026-12-14 | 首次 Tatoeba 补充：15,129 条例句、5,393 词、5,020 条中文；关系未动 |
