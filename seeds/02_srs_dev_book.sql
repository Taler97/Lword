-- 02 · srs-service 本地联调用词书（开发样例，不是生产数据）
--
-- 为什么需要它：抽词、会话、复习这套流程，没有 book_words 就一步都走不动；
-- 而真实词书要等 word 线按 docs/historyDesign/08 D-1 的 50/35/15 分位重算 freq_band 之后才有。
-- 这份样例只保证"能跑通"，词条正文仍在 svc_word，这里只放 id 与频段。
--
-- 执行：
--   psql "postgresql://svc_srs:<pwd>@<host>:5432/svc_srs" -f seeds/02_srs_dev_book.sql
-- 重复执行安全：全部 ON CONFLICT DO NOTHING / DO UPDATE。

BEGIN;

-- 一本 300 词的样例书：50% 高频 / 35% 中频 / 15% 低频（150 / 105 / 45）
INSERT INTO books (id, name, description, total_count, category, difficulty)
VALUES (1, '四级核心词（开发样例）', '本地联调用，非生产词书', 300, 'cet4', 'easy')
ON CONFLICT (id) DO UPDATE
   SET name = EXCLUDED.name,
       description = EXCLUDED.description,
       total_count = EXCLUDED.total_count;

INSERT INTO book_words (book_id, word_id, freq_band)
SELECT 1,
       g,
       CASE WHEN g <= 150 THEN 1 WHEN g <= 255 THEN 2 ELSE 3 END
FROM generate_series(1, 300) AS g
ON CONFLICT (book_id, word_id) DO NOTHING;

-- 显式给了 id，序列要跟上，否则之后 INSERT 不指定 id 会撞主键
SELECT setval('books_id_seq', GREATEST((SELECT COALESCE(max(id), 1) FROM books), 1));

COMMIT;

-- 自检：三段应分别为 150 / 105 / 45
-- SELECT freq_band, count(*) FROM book_words WHERE book_id = 1 GROUP BY freq_band ORDER BY freq_band;