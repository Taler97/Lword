"""数据访问层。所有 SQL 只出现在这里，方便评审时一次看完。

约定：
  - 时间列是 `timestamp without time zone`，存的是 **UTC**；
  - 参数一律用 $1..$n，绝不拼字符串；
  - 每个函数只做一件事，事务边界留给 service 层。
"""

from __future__ import annotations

from datetime import date, datetime, timedelta, timezone
from typing import Any, Iterable, Sequence

from app.db import execute, fetch_all, fetch_one, fetch_val


# ---------------------------------------------------------------------------
# 书
# ---------------------------------------------------------------------------


async def list_books_for_user(
    user_id: int, category: str | None = None, limit: int = 100
) -> list[Any]:
    """词书列表 + 该用户对每本书的已学词数（进度按"已学/总数"算，不读 user_books.progress 的陈旧值）。"""
    where = "WHERE b.category = $2" if category else ""
    params: list[Any] = [user_id] + ([category] if category else [])
    n = len(params) + 1
    return await fetch_all(
        f"""
        SELECT b.id, b.name, b.description, b.category, b.difficulty,
               count(bw.word_id) AS total_count,
               count(*) FILTER (WHERE ls.mastery <> 'new') AS learned_count,
               coalesce(ub.is_current, false) AS is_current,
               (ub.book_id IS NOT NULL) AS joined
          FROM books b
          LEFT JOIN book_words bw ON bw.book_id = b.id
          LEFT JOIN learning_states ls ON ls.word_id = bw.word_id AND ls.user_id = $1
          LEFT JOIN user_books ub ON ub.book_id = b.id AND ub.user_id = $1
          {where}
         GROUP BY b.id, ub.book_id, ub.is_current
         ORDER BY b.id
         LIMIT ${n}
        """,
        *params,
        limit,
    )


async def get_book(book_id: int) -> Any | None:
    return await fetch_one(
        """SELECT id, name, description, total_count, category, difficulty
             FROM books WHERE id = $1""",
        book_id,
    )


async def get_user_book(user_id: int, book_id: int) -> Any | None:
    return await fetch_one(
        "SELECT * FROM user_books WHERE user_id = $1 AND book_id = $2",
        user_id, book_id,
    )


async def upsert_user_book(user_id: int, book_id: int, make_current: bool = True) -> Any:
    if make_current:
        await execute("UPDATE user_books SET is_current = false WHERE user_id = $1", user_id)
    return await fetch_one(
        """INSERT INTO user_books (user_id, book_id, is_current, progress)
                VALUES ($1, $2, $3, 0)
           ON CONFLICT (user_id, book_id)
           DO UPDATE SET is_current = EXCLUDED.is_current
             RETURNING *""",
        user_id, book_id, make_current,
    )


async def current_book_id(user_id: int) -> Mapping[str, Any] | None:
    """返回 {"book_id": ...} 而不是裸 int：调用方统一按行取，fake 与真实 repo 同形。"""
    return await fetch_one(
        "SELECT book_id FROM user_books WHERE user_id = $1 AND is_current LIMIT 1",
        user_id,
    )


async def book_word_count(book_id: int) -> int:
    row = await fetch_one("SELECT count(*) AS n FROM book_words WHERE book_id = $1", book_id)
    return int(row["n"]) if row else 0


async def learned_words_in_book(user_id: int, book_id: int) -> int:
    """本书中该用户"已开过学"的词数（mastery 非 new，跳过不算）。"""
    row = await fetch_one(
        """SELECT count(*) AS n
             FROM book_words bw
             JOIN learning_states ls ON ls.word_id = bw.word_id AND ls.user_id = $1
            WHERE bw.book_id = $2 AND ls.mastery <> 'new'""",
        user_id, book_id,
    )
    return int(row["n"]) if row else 0


# ---------------------------------------------------------------------------
# 候选池 / 已见词
# ---------------------------------------------------------------------------


async def book_candidates(book_id: int) -> list[tuple[int, int | None]]:
    rows = await fetch_all(
        "SELECT word_id, freq_band FROM book_words WHERE book_id = $1",
        book_id,
    )
    return [(int(r["word_id"]), r["freq_band"]) for r in rows]


async def seen_word_ids(user_id: int) -> set[int]:
    """学过的 + 跳过的 = 不再抽到（PRD：跳过词计已见）。"""
    learned = await fetch_all(
        "SELECT word_id FROM learning_states WHERE user_id = $1", user_id
    )
    skipped = await fetch_all(
        """SELECT DISTINCT ddw.word_id
             FROM daily_draw_words ddw
             JOIN daily_draws dd ON dd.id = ddw.draw_id
            WHERE dd.user_id = $1 AND ddw.status = 'skipped'""",
        user_id,
    )
    return {int(r["word_id"]) for r in learned} | {int(r["word_id"]) for r in skipped}


# ---------------------------------------------------------------------------
# 每日抽词
# ---------------------------------------------------------------------------


async def get_or_create_draw(user_id: int, draw_date: date) -> int:
    row = await fetch_one(
        """INSERT INTO daily_draws (user_id, draw_date, status)
                VALUES ($1, $2, 'pending')
           ON CONFLICT (user_id, draw_date) DO UPDATE SET status = daily_draws.status
             RETURNING id""",
        user_id, draw_date,
    )
    return int(row["id"])


async def fetch_one_draw_id(user_id: int, draw_date: date) -> Mapping[str, Any] | None:
    return await fetch_one(
        "SELECT id, status FROM daily_draws WHERE user_id = $1 AND draw_date = $2",
        user_id,
        draw_date,
    )


async def add_draw_words(draw_id: int, words: Sequence[tuple[int, int | None]]) -> None:
    if not words:
        return
    await execute(
        """INSERT INTO daily_draw_words (draw_id, word_id, freq_band)
                SELECT $1, w, b FROM unnest($2::bigint[], $3::smallint[]) AS t(w, b)
           ON CONFLICT (draw_id, word_id) DO NOTHING""",
        draw_id,
        [w for w, _ in words],
        [b for _, b in words],
    )


async def draw_words(draw_id: int) -> list[Any]:
    return await fetch_all(
        """SELECT word_id, freq_band, status
             FROM daily_draw_words WHERE draw_id = $1 ORDER BY id""",
        draw_id,
    )


async def mark_draw_word(draw_id: int, word_id: int, status: str) -> None:
    await execute(
        "UPDATE daily_draw_words SET status = $3 WHERE draw_id = $1 AND word_id = $2",
        draw_id, word_id, status,
    )


async def finish_draw(draw_id: int) -> None:
    await execute("UPDATE daily_draws SET status = 'done' WHERE id = $1", draw_id)


# ---------------------------------------------------------------------------
# 学习状态
# ---------------------------------------------------------------------------


async def get_state(user_id: int, word_id: int) -> Any | None:
    return await fetch_one(
        "SELECT * FROM learning_states WHERE user_id = $1 AND word_id = $2",
        user_id, word_id,
    )


async def states_batch(user_id: int, word_ids: Sequence[int]) -> list[Any]:
    return await fetch_all(
        "SELECT * FROM learning_states WHERE user_id = $1 AND word_id = ANY($2::bigint[])",
        user_id, list(word_ids),
    )


async def states_page(user_id: int, limit: int, offset: int) -> list[Any]:
    return await fetch_all(
        """SELECT * FROM learning_states WHERE user_id = $1
            ORDER BY id LIMIT $2 OFFSET $3""",
        user_id, limit, offset,
    )


async def count_states(user_id: int) -> int:
    return int(await fetch_val("SELECT count(*) FROM learning_states WHERE user_id = $1", user_id) or 0)


async def due_states(user_id: int, now: datetime) -> list[Any]:
    return await fetch_all(
        """SELECT * FROM learning_states
            WHERE user_id = $1 AND next_review_at IS NOT NULL AND next_review_at <= $2
            ORDER BY next_review_at""",
        user_id, now,
    )


async def upsert_state(
    *,
    user_id: int,
    word_id: int,
    mastery: str,
    stability: float | None,
    difficulty: float | None,
    retrievability: float | None,
    next_review_at: datetime | None,
    last_reviewed_at: datetime,
    consecutive_correct_no_hint: int,
    total_hints: int,
    last_result: str,
    lapses: int,
) -> Any:
    return await fetch_one(
        """INSERT INTO learning_states
              (user_id, word_id, mastery, stability, difficulty, retrievability,
               next_review_at, last_reviewed_at, consecutive_correct_no_hint,
               total_hints, last_result, lapses)
           VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
           ON CONFLICT (user_id, word_id) DO UPDATE SET
               mastery                    = EXCLUDED.mastery,
               stability                  = EXCLUDED.stability,
               difficulty                 = EXCLUDED.difficulty,
               retrievability             = EXCLUDED.retrievability,
               next_review_at             = EXCLUDED.next_review_at,
               last_reviewed_at           = EXCLUDED.last_reviewed_at,
               consecutive_correct_no_hint= EXCLUDED.consecutive_correct_no_hint,
               total_hints                = EXCLUDED.total_hints,
               last_result                = EXCLUDED.last_result,
               lapses                     = EXCLUDED.lapses,
               updated_at                 = now()
             RETURNING *""",
        user_id, word_id, mastery, stability, difficulty, retrievability,
        next_review_at, last_reviewed_at, consecutive_correct_no_hint,
        total_hints, last_result, lapses,
    )


# ---------------------------------------------------------------------------
# 记录
# ---------------------------------------------------------------------------


async def insert_new_word_record(user_id: int, word_id: int, self_eval: str) -> None:
    await execute(
        "INSERT INTO new_word_records (user_id, word_id, self_eval) VALUES ($1,$2,$3)",
        user_id, word_id, self_eval,
    )


async def insert_review_record(
    *,
    user_id: int,
    word_id: int,
    rating: str,
    hint_level: str,
    interval_before: int,
    interval_after: int,
    stability_before: float | None,
    stability_after: float | None,
    model_kind: str,
    reviewed_at: datetime,
) -> None:
    await execute(
        """INSERT INTO review_records
              (user_id, word_id, rating, hint_level, interval_before, interval_after,
               stability_before, stability_after, model_kind, reviewed_at)
           VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)""",
        user_id, word_id, rating, hint_level, interval_before, interval_after,
        stability_before, stability_after, model_kind, reviewed_at,
    )


async def activity_dates(user_id: int, days: int = 400) -> list[datetime]:
    """打过卡的时刻（新词提交 + 复习提交），用于算 streak。"""
    cutoff = datetime.now(timezone.utc).replace(tzinfo=None) - timedelta(days=days)
    rows = await fetch_all(
        """SELECT created_at AS ts FROM new_word_records
            WHERE user_id = $1 AND created_at >= $2
           UNION ALL
           SELECT reviewed_at AS ts FROM review_records
            WHERE user_id = $1 AND reviewed_at >= $2""",
        user_id, cutoff,
    )
    return [r["ts"] for r in rows]


async def review_records_export(
    user_id: int,
    since: datetime,
    until: datetime | None,
    limit: int,
    offset: int,
) -> list[Any]:
    """训练导出（docs/02 §4.1）：白名单字段，闭区间，按 reviewed_at 升序。"""
    return await fetch_all(
        """SELECT word_id, rating, hint_level, reviewed_at,
                  interval_before, interval_after, stability_before, stability_after
             FROM review_records
            WHERE user_id = $1
              AND reviewed_at >= $2
              AND ($3::timestamptz IS NULL OR reviewed_at <= $3)
            ORDER BY reviewed_at
            LIMIT $4 OFFSET $5""",
        user_id, since, until, limit, offset,
    )


async def count_review_records(user_id: int, since: datetime, until: datetime | None) -> int:
    """docs/02 §0.3：列表接口响应必须带 total。"""
    count = await fetch_val(
        """SELECT count(*) FROM review_records
            WHERE user_id = $1
              AND reviewed_at >= $2
              AND ($3::timestamptz IS NULL OR reviewed_at <= $3)""",
        user_id, since, until,
    )
    return int(count or 0)


# ---------------------------------------------------------------------------
# 会话
# ---------------------------------------------------------------------------


async def create_session(user_id: int, kind: str, word_ids: Iterable[int], ttl_hours: int = 12) -> Any:
    return await fetch_one(
        """INSERT INTO sessions (session_uid, user_id, kind, word_ids, cursor, expires_at)
           VALUES ($1, $2, $3, $4::jsonb, 0, now() + make_interval(hours => $5))
             RETURNING *""",
        _new_uid(), user_id, kind, list(word_ids), ttl_hours,
    )


async def get_session(session_uid: str) -> Any | None:
    return await fetch_one("SELECT * FROM sessions WHERE session_uid = $1", session_uid)


async def set_session_cursor(session_uid: str, cursor: int) -> None:
    await execute("UPDATE sessions SET cursor = $2 WHERE session_uid = $1", session_uid, cursor)


def _new_uid() -> str:
    import uuid

    return uuid.uuid4().hex


# ---------------------------------------------------------------------------
# 生词本
# ---------------------------------------------------------------------------


async def notebook_list(user_id: int, limit: int, offset: int, source: str | None = None) -> list[Any]:
    return await fetch_all(
        """SELECT id, word_id, source, added_at
             FROM notebook_entries
            WHERE user_id = $1 AND removed_at IS NULL
              AND ($4::text IS NULL OR source = $4)
            ORDER BY added_at DESC LIMIT $2 OFFSET $3""",
        user_id, limit, offset, source,
    )


async def notebook_count(user_id: int, source: str | None = None) -> int:
    row = await fetch_one(
        """SELECT count(*) AS n FROM notebook_entries
            WHERE user_id = $1 AND removed_at IS NULL
              AND ($2::text IS NULL OR source = $2)""",
        user_id, source,
    )
    return int(row["n"]) if row else 0


async def notebook_add(user_id: int, word_id: int, source: str) -> Any:
    # 之前删过的可以重新加回来：先看有没有历史行
    existing = await fetch_one(
        "SELECT * FROM notebook_entries WHERE user_id = $1 AND word_id = $2 ORDER BY id DESC LIMIT 1",
        user_id, word_id,
    )
    if existing and existing["removed_at"] is None:
        return existing
    if existing:
        # 之前删过：复用同一行，恢复成有效
        return await fetch_one(
            """UPDATE notebook_entries
                  SET removed_at = NULL, added_at = now(), source = $2
                WHERE id = $1 RETURNING *""",
            existing["id"], source,
        )
    return await fetch_one(
        "INSERT INTO notebook_entries (user_id, word_id, source) VALUES ($1,$2,$3) RETURNING *",
        user_id, word_id, source,
    )


async def notebook_remove(user_id: int, word_id: int) -> int:
    row = await fetch_one(
        """UPDATE notebook_entries SET removed_at = now()
            WHERE user_id = $1 AND word_id = $2 AND removed_at IS NULL
              RETURNING id""",
        user_id, word_id,
    )
    return int(row["id"]) if row else 0