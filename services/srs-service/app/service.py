"""业务编排层：把 domain 的纯函数、repo 的 SQL、clients 的下游调用拼起来。

这一层是**唯一**决定"先写什么后写什么"的地方，也是唯一知道事务边界的地方。
路由层只做参数校验和响应包装，不许在这里之外写业务分支。
"""

from __future__ import annotations

import hashlib
import logging
from dataclasses import asdict
from datetime import datetime, timezone
from typing import Any, Sequence

from app import clients, db, repo
from app.config import get_settings
from app.domain import draw as draw_mod
from app.domain import mapping, ordering, schedule
from app.domain import streak as streak_mod
from app.errors import (
    ERR_BAD_REQUEST,
    ERR_BAD_STATE,
    ERR_BOOK_NOT_FOUND,
    ERR_STATE_NOT_FOUND,
    ApiError,
)
from app.schemas import parse_id, word_ref

log = logging.getLogger("srs.service")

#: 单次新词会话 / 复习会话的最大容量
MAX_SESSION_SIZE = 500

#: PRD 4.2：一本书学到 98% 即"本册完成"，前端据此提示切换下一本
COMPLETION_PCT = 98


def utcnow() -> datetime:
    """naive UTC，与库里 `timestamp without time zone` 对齐。"""
    return datetime.now(timezone.utc).replace(tzinfo=None)


def _request_tz():
    """本次请求的时区：X-User-TZ 优先，否则用 SRS_DEFAULT_TZ（D-2）。"""
    from app import tzctx

    return schedule.resolve_tz(tzctx.current_user_tz() or get_settings().default_tz)


def _seed_for(user_id: int, day) -> int:
    """同一天同一个用户，抽出来的词必须一样（刷新页面不该换词）。"""
    raw = f"{user_id}:{day.isoformat()}".encode()
    return int(hashlib.sha256(raw).hexdigest()[:8], 16)


# ---------------------------------------------------------------------------
# 书
# ---------------------------------------------------------------------------


def _pct(learned: int, total: int) -> int:
    if total <= 0:
        return 0
    return min(100, round(learned * 100 / total))


async def list_books(user_id: int, category: str | None = None) -> list[dict]:
    rows = await repo.list_books_for_user(user_id, category)
    out: list[dict] = []
    for r in rows:
        total = int(r["total_count"] or 0)
        learned = int(r["learned_count"] or 0)
        pct = _pct(learned, total)
        out.append(
            {
                "id": r["id"],
                "name": r["name"],
                "description": r["description"],
                "total_count": total,
                "learned_count": learned,
                "progress": pct,
                "joined": bool(r["joined"]),
                "is_current": bool(r["is_current"]),
                "completed": pct >= COMPLETION_PCT,
                "category": r["category"],
                "difficulty": r["difficulty"],
            }
        )
    return out


async def book_detail(user_id: int, book_id: int) -> dict:
    book = await repo.get_book(book_id)
    if not book:
        raise ApiError(ERR_BOOK_NOT_FOUND, f"词书不存在：{book_id}")
    ub = await repo.get_user_book(user_id, book_id)
    total = await repo.book_word_count(book_id)
    learned = await repo.learned_words_in_book(user_id, book_id)
    pct = _pct(learned, total)
    return {
        "id": book["id"],
        "name": book["name"],
        "description": book["description"],
        "total_count": total,
        "learned_count": learned,
        "progress": pct,
        "completed": pct >= COMPLETION_PCT,
        "category": book["category"],
        "difficulty": book["difficulty"],
        "joined": ub is not None,
        "is_current": bool(ub["is_current"]) if ub else False,
    }


async def join_book(user_id: int, book_id: int) -> dict:
    book = await repo.get_book(book_id)
    if not book:
        raise ApiError(ERR_BOOK_NOT_FOUND, f"词书不存在：{book_id}")
    ub = await repo.upsert_user_book(user_id, book_id, make_current=True)
    total = await repo.book_word_count(book_id)
    learned = await repo.learned_words_in_book(user_id, book_id)
    return {
        "book_id": book_id,
        "is_current": ub["is_current"],
        "progress": _pct(learned, total),
        "total_count": total,
        "learned_count": learned,
    }


async def _resolve_book_id(user_id: int, book_id: int | None) -> int:
    if book_id is not None:
        book = await repo.get_book(book_id)
        if not book:
            raise ApiError(ERR_BOOK_NOT_FOUND, f"词书不存在：{book_id}")
        if await repo.get_user_book(user_id, book_id) is None:
            await repo.upsert_user_book(user_id, book_id, make_current=True)
        return book_id

    row = await repo.current_book_id(user_id)
    if row is None:
        raise ApiError(ERR_BAD_REQUEST, "尚未选择词书：先 POST /srs/books/{book_id}/join")
    return int(row["book_id"])


# ---------------------------------------------------------------------------
# 抽词
# ---------------------------------------------------------------------------


async def draw_today(
    user_id: int,
    *,
    book_id: int | None = None,
    now: datetime | None = None,
) -> dict:
    """抽今天的词（幂等：当天重复调用返回同一批）。"""
    s = get_settings()
    now = now or utcnow()
    tz = _request_tz()
    draw_date = schedule.local_date(now, tz)

    book_id = await _resolve_book_id(user_id, book_id)
    settings = await clients.get_user_settings(user_id)

    # 积压 = 现在已到期的复习数
    due = await repo.due_states(user_id, now)
    backlog = len(due)

    candidates = await repo.book_candidates(book_id)
    seen = await repo.seen_word_ids(user_id)
    pools = draw_mod.group_candidates(candidates, seen)

    n = ordering.effective_new_word_count(settings.daily_new_words, backlog)
    result = draw_mod.draw(pools, n, seed=_seed_for(user_id, draw_date))

    draw_id = await repo.get_or_create_draw(user_id, draw_date)
    existing = await repo.draw_words(draw_id)
    if existing:
        # 当天已经抽过，尊重已有结果（用户可能已经学了一部分）
        words = [(int(r["word_id"]), draw_mod.pick_band(0, r["freq_band"])) for r in existing]
        return {
            "draw_date": draw_date.isoformat(),
            "book_id": book_id,
            "words": [{"word_id": word_ref(w), "freq_band": b} for w, b in words],
            "per_band": {b: sum(1 for _, band in words if band == b) for b in draw_mod.BANDS},
            "backlog": backlog,
            "new_words_effective": n,
            "shortage": 0,
            "reused": True,
        }

    bands = _bands_for(result, pools)
    await repo.add_draw_words(draw_id, list(zip(result.word_ids, bands)))
    return {
        "draw_date": draw_date.isoformat(),
        "book_id": book_id,
        "words": [{"word_id": word_ref(w), "freq_band": b} for w, b in zip(result.word_ids, bands)],
        "per_band": result.per_band,
        "backlog": backlog,
        "new_words_effective": n,
        "shortage": result.shortage,
        "reused": False,
    }


def _bands_for(result: draw_mod.DrawResult, pools: dict[int, list[int]]) -> list[int | None]:
    band_of = {w: b for b, ws in pools.items() for w in ws}
    return [band_of.get(w) for w in result.word_ids]


# ---------------------------------------------------------------------------
# 今日任务
# ---------------------------------------------------------------------------


def _today_items(items: Sequence[ordering.TodayItem]) -> list[dict]:
    """TodayItem 里的 word_id 是内部 bigint，对外一律换成 `w_xxxxxxxx`。"""
    out: list[dict] = []
    for item in items:
        row = asdict(item)
        row["word_id"] = word_ref(item.word_id)
        out.append(row)
    return out


async def today(user_id: int, *, now: datetime | None = None) -> dict:
    s = get_settings()
    now = now or utcnow()
    tz = _request_tz()
    today_start = schedule.today_start_utc(now, tz)
    draw_date = schedule.local_date(now, tz)

    settings = await clients.get_user_settings(user_id)

    again_items: list[ordering.TodayItem] = []
    due_items: list[ordering.TodayItem] = []
    for row in await repo.due_states(user_id, now):
        kind = ordering.classify(
            next_review_at=row["next_review_at"],
            last_result=row["last_result"],
            now=now,
            today_start=today_start,
        )
        if kind is None:
            continue
        item = ordering.TodayItem(
            word_id=int(row["word_id"]),
            kind=kind,
            next_review_at=row["next_review_at"],
            last_result=row["last_result"],
        )
        (again_items if kind == "again" else due_items).append(item)

    new_items: list[ordering.TodayItem] = []
    draw_id_row = await repo.fetch_one_draw_id(user_id, draw_date)
    if draw_id_row:
        for row in await repo.draw_words(int(draw_id_row["id"])):
            if row["status"] == "pending":
                new_items.append(
                    ordering.TodayItem(
                        word_id=int(row["word_id"]), kind="new", band=row["freq_band"]
                    )
                )

    plan = ordering.build_today(
        again=again_items,
        due=due_items,
        new=new_items,
        configured_new_words=settings.daily_new_words,
    )
    return {
        "date": draw_date.isoformat(),
        "total": plan.total,
        "backlog": plan.backlog,
        "deferred_due": plan.deferred_due,
        "new_words_effective": plan.new_words_effective,
        "sections": {
            "again": _today_items(plan.again),
            "due": _today_items(plan.due),
            "new": _today_items(plan.new),
        },
    }


# ---------------------------------------------------------------------------
# 新词会话
# ---------------------------------------------------------------------------


async def open_new_session(user_id: int, *, size: int | None = None, now: datetime | None = None) -> dict:
    now = now or utcnow()
    draw = await draw_today(user_id, now=now)
    word_ids = [parse_id(w["word_id"], field="word_id") for w in draw["words"]][
        : size or MAX_SESSION_SIZE
    ]
    if not word_ids:
        return {"session_id": None, "kind": "new", "total": 0, "words": [], "expires_at": None}

    session = await repo.create_session(user_id, "new", word_ids)
    return {
        "session_id": session["session_uid"],
        "kind": "new",
        "total": len(word_ids),
        "cursor": 0,
        "words": [{"word_id": word_ref(w), "index": i} for i, w in enumerate(word_ids)],
        "expires_at": _iso(session["expires_at"]),
    }


async def get_session_view(user_id: int, session_uid: str) -> dict:
    session = await repo.get_session(session_uid)
    if session is None or int(session["user_id"]) != user_id:
        raise ApiError(ERR_STATE_NOT_FOUND, "会话不存在")
    if session["expires_at"] is not None and session["expires_at"] < utcnow():
        raise ApiError(ERR_BAD_STATE, "会话已过期")
    word_ids = list(session["word_ids"] or [])
    cursor = int(session["cursor"])
    return {
        "session_id": session["session_uid"],
        "kind": session["kind"],
        "total": len(word_ids),
        "cursor": cursor,
        "words": [{"word_id": word_ref(w), "index": i} for i, w in enumerate(word_ids)],
    }


async def session_flow(
    user_id: int, kind: str, session_id: str | None = None, *, now: datetime | None = None
) -> dict:
    """`GET /session/new|review?session_id=` —— 带了 id 就是断点续学，没带就新开一个。"""
    if session_id:
        view = await get_session_view(user_id, session_id)
        if view["kind"] != kind:
            raise ApiError(ERR_BAD_STATE, f"该会话不是 {kind} 会话")
        return view
    if kind == "new":
        return await open_new_session(user_id, now=now)
    if kind == "review":
        return await open_review_session(user_id, now=now)
    raise ApiError(ERR_BAD_REQUEST, f"kind 非法：{kind}")


async def submit_new_word(
    user_id: int,
    session_uid: str,
    word_id: int,
    self_eval: str,
    *,
    now: datetime | None = None,
) -> dict:
    word_id = parse_id(word_id, field="word_id")
    s = get_settings()
    now = now or utcnow()
    tz = _request_tz()

    session = await repo.get_session(session_uid)
    if session is None or int(session["user_id"]) != user_id:
        raise ApiError(ERR_STATE_NOT_FOUND, "会话不存在")
    if session["kind"] != "new":
        raise ApiError(ERR_BAD_STATE, "该会话不是新词会话")
    word_ids = list(session["word_ids"] or [])
    if word_id not in word_ids:
        raise ApiError(ERR_BAD_STATE, f"word_id {word_id} 不在本次会话中")

    rating = mapping.self_eval_to_rating(self_eval)
    grade = mapping.rating_to_grade(rating)
    settings = await clients.get_user_settings(user_id)

    outcome = await clients.compute_interval(
        user_id=user_id,
        word_id=word_id,
        rating=grade,
        elapsed_days=None,
        stability=None,
        difficulty=None,
    )

    next_review_at = schedule.tomorrow_start_utc(now, tz)  # D-2：当天不进复习
    stability = outcome.stability if not outcome.degraded else None
    difficulty = outcome.difficulty if not outcome.degraded else None

    # docs/07：状态、记录、当日抽词标记、会话游标要么一起成，要么一起不成
    async with db.transaction():
        await repo.insert_new_word_record(user_id, word_id, self_eval)
        await repo.upsert_state(
            user_id=user_id,
            word_id=word_id,
            mastery="learning",
            stability=stability,
            difficulty=difficulty,
            retrievability=1.0,
            next_review_at=next_review_at,
            last_reviewed_at=now,
            consecutive_correct_no_hint=1 if rating in ("good", "easy") else 0,
            total_hints=0,
            last_result=rating,
            lapses=0,
        )

        draw_date = schedule.local_date(now, tz)
        draw_row = await repo.fetch_one_draw_id(user_id, draw_date)
        if draw_row:
            await repo.mark_draw_word(int(draw_row["id"]), word_id, "learned")

        cursor = word_ids.index(word_id) + 1
        await repo.set_session_cursor(session_uid, cursor)

    return {
        "word_id": word_ref(word_id),
        "rating": rating,
        "next_review_at": _iso(next_review_at),
        "next_index": cursor,
        "total": len(word_ids),
        "done": cursor >= len(word_ids),
        "model_kind": outcome.model_kind,
        "degraded": outcome.degraded,
        "hint_enabled": settings.hint_enabled,
    }


async def skip_word(user_id: int, word_id: int, *, now: datetime | None = None) -> dict:
    word_id = parse_id(word_id, field="word_id")
    s = get_settings()
    now = now or utcnow()
    tz = _request_tz()
    draw_date = schedule.local_date(now, tz)
    draw_row = await repo.fetch_one_draw_id(user_id, draw_date)
    if draw_row is None:
        raise ApiError(ERR_BAD_STATE, "今天还没有抽词")
    await repo.mark_draw_word(int(draw_row["id"]), word_id, "skipped")
    return {"word_id": word_ref(word_id), "status": "skipped"}


# ---------------------------------------------------------------------------
# 复习
# ---------------------------------------------------------------------------


async def open_review_session(user_id: int, *, now: datetime | None = None) -> dict:
    now = now or utcnow()
    rows = await repo.due_states(user_id, now)
    word_ids = [int(r["word_id"]) for r in rows][:MAX_SESSION_SIZE]
    if not word_ids:
        return {"session_id": None, "kind": "review", "total": 0, "words": [], "expires_at": None}
    session = await repo.create_session(user_id, "review", word_ids)
    return {
        "session_id": session["session_uid"],
        "kind": "review",
        "total": len(word_ids),
        "cursor": 0,
        "words": [{"word_id": word_ref(w), "index": i} for i, w in enumerate(word_ids)],
        "expires_at": _iso(session["expires_at"]),
    }


async def submit_review(
    user_id: int,
    session_uid: str,
    word_id: int,
    rating: str,
    hint_level: str = "none",
    *,
    now: datetime | None = None,
) -> dict:
    word_id = parse_id(word_id, field="word_id")
    s = get_settings()
    now = now or utcnow()
    tz = _request_tz()

    session = await repo.get_session(session_uid)
    if session is None or int(session["user_id"]) != user_id:
        raise ApiError(ERR_STATE_NOT_FOUND, "会话不存在")
    if session["kind"] != "review":
        raise ApiError(ERR_BAD_STATE, "该会话不是复习会话")
    word_ids = list(session["word_ids"] or [])
    if word_id not in word_ids:
        raise ApiError(ERR_BAD_STATE, f"word_id {word_id} 不在本次会话中")

    state = await repo.get_state(user_id, word_id)
    if state is None:
        raise ApiError(ERR_STATE_NOT_FOUND, f"没有该词的学习状态：{word_id}")

    effective = mapping.effective_rating(rating, hint_level)
    grade = mapping.rating_to_grade(effective)

    interval_before = schedule.days_between(state["last_reviewed_at"], state["next_review_at"], tz)
    elapsed = schedule.elapsed_days(state["last_reviewed_at"], now, tz)
    stability_before = state["stability"]

    outcome = await clients.compute_interval(
        user_id=user_id,
        word_id=word_id,
        rating=grade,
        elapsed_days=elapsed,
        stability=stability_before,
        difficulty=state["difficulty"],
    )

    if outcome.degraded or outcome.interval is None:
        # docs/07：FSRS 状态不变、次日顺延、记录照写
        interval_after = interval_before
        next_review_at = schedule.degraded_next_review(now, tz)
        stability_after = stability_before
        difficulty_after = state["difficulty"]
        # 降级时并没有模型真正参与调度；但 review_records 要能回答"当时这个用户
        # 跑的是哪套模型"，否则个性化上线后训练侧分不清两桶（评审 #2）。取用户配置，
        # 拿不到就退回服务端默认（clients.get_user_settings 自带兜底）。
        model_kind = (await clients.get_user_settings(user_id)).model_kind
        degraded = True
        log.warning("复习降级 user=%s word=%s reason=%s", user_id, word_id, outcome.reason)
    else:
        interval_after = outcome.interval
        next_review_at = schedule.apply_interval(now, interval_after, tz)
        stability_after = outcome.stability
        difficulty_after = outcome.difficulty
        model_kind = outcome.model_kind
        degraded = False

    consecutive = mapping.next_consecutive_correct(
        int(state["consecutive_correct_no_hint"]), effective, hint_level
    )
    lapses = int(state["lapses"]) + (1 if effective == "again" else 0)
    hints_added = 0 if hint_level == "none" else 1
    mastery = mapping.derive_mastery(
        reviewed=True, stability=stability_after, consecutive=consecutive
    )

    # 复习记录 + 状态 + 游标同一事务：中途失败不能留下"记录写了状态没写"
    async with db.transaction():
        await repo.insert_review_record(
            user_id=user_id,
            word_id=word_id,
            rating=effective,
            hint_level=hint_level,
            interval_before=interval_before,
            interval_after=interval_after,
            stability_before=stability_before,
            stability_after=stability_after,
            model_kind=model_kind,
            reviewed_at=now,
        )
        await repo.upsert_state(
            user_id=user_id,
            word_id=word_id,
            mastery=mastery,
            stability=stability_after,
            difficulty=difficulty_after,
            retrievability=None,
            next_review_at=next_review_at,
            last_reviewed_at=now,
            consecutive_correct_no_hint=consecutive,
            total_hints=int(state["total_hints"]) + hints_added,
            last_result=effective,
            lapses=lapses,
        )

        cursor = word_ids.index(word_id) + 1
        await repo.set_session_cursor(session_uid, cursor)

    return {
        "word_id": word_ref(word_id),
        "rating": effective,
        "rating_input": rating,
        "hint_level": hint_level,
        "interval_before": interval_before,
        "interval_after": interval_after,
        "next_review_at": _iso(next_review_at),
        "stability": stability_after,
        "difficulty": difficulty_after,
        "mastery": mastery,
        "lapses": lapses,
        "model_kind": model_kind,
        "degraded": degraded,
        "next_index": cursor,
        "total": len(word_ids),
        "done": cursor >= len(word_ids),
    }


# ---------------------------------------------------------------------------
# 状态 / 续航 / 生词本
# ---------------------------------------------------------------------------


async def state_view(user_id: int, word_id: int) -> dict:
    word_id = parse_id(word_id, field="word_id")
    state = await repo.get_state(user_id, word_id)
    if state is None:
        raise ApiError(ERR_STATE_NOT_FOUND, f"没有该词的学习状态：{word_id}")
    return {
        "word_id": word_ref(int(state["word_id"])),
        "mastery": state["mastery"],
        "stability": state["stability"],
        "difficulty": state["difficulty"],
        "next_review_at": _iso(state["next_review_at"]),
        "last_reviewed_at": _iso(state["last_reviewed_at"]),
        "last_result": state["last_result"],
        "lapses": state["lapses"],
        "consecutive_correct_no_hint": state["consecutive_correct_no_hint"],
        "total_hints": state["total_hints"],
    }


async def streak_view(user_id: int, *, now: datetime | None = None) -> dict:
    s = get_settings()
    now = now or utcnow()
    tz = _request_tz()
    stamps = await repo.activity_dates(user_id)
    dates = {schedule.local_date(ts, tz) for ts in stamps}
    current, longest = streak_mod.compute_streak(dates, schedule.local_date(now, tz))
    return {
        "current": current,
        "longest": longest,
        "active_today": streak_mod.is_active_today(dates, schedule.local_date(now, tz)),
    }


async def notebook_list(user_id: int, page: int, page_size: int, source: str | None = None) -> dict:
    page = max(1, page)
    page_size = min(200, max(1, page_size))
    if source is not None and source not in ("srs", "reading", "manual"):
        raise ApiError(ERR_BAD_REQUEST, f"source 非法：{source}")
    rows = await repo.notebook_list(user_id, page_size, (page - 1) * page_size, source)
    total = await repo.notebook_count(user_id, source)
    return {
        "items": [
            {"word_id": word_ref(r["word_id"]), "source": r["source"], "added_at": _iso(r["added_at"])}
            for r in rows
        ],
        "page": page,
        "page_size": page_size,
        "total": total,
    }


async def notebook_add(user_id: int, word_id: int, source: str = "srs") -> dict:
    word_id = parse_id(word_id, field="word_id")
    if source not in ("srs", "reading", "manual"):
        raise ApiError(ERR_BAD_REQUEST, f"source 非法：{source}")
    row = await repo.notebook_add(user_id, word_id, source)
    return {"word_id": word_ref(word_id), "source": row["source"], "added_at": _iso(row["added_at"])}


async def notebook_remove(user_id: int, word_id: int) -> dict:
    word_id = parse_id(word_id, field="word_id")
    removed = await repo.notebook_remove(user_id, word_id)
    if not removed:
        raise ApiError(ERR_STATE_NOT_FOUND, f"生词本里没有该词：{word_id}")
    return {"word_id": word_ref(word_id), "removed": True}


# ---------------------------------------------------------------------------
# 内部接口（给 read-service / stats-service 用）
# ---------------------------------------------------------------------------


async def internal_states_batch(user_id: int, word_ids: Sequence[int]) -> dict:
    s = get_settings()
    ids = list(dict.fromkeys(int(w) for w in word_ids))
    if len(ids) > s.internal_batch_limit:
        from app.errors import ERR_QUOTA

        raise ApiError(ERR_QUOTA, f"word_ids 超过上限 {s.internal_batch_limit}，实际 {len(ids)}")
    rows = await repo.states_batch(user_id, ids)
    found = {
        int(r["word_id"]): {
            "word_id": int(r["word_id"]),
            "mastery": r["mastery"],
            "stability": r["stability"],
            "difficulty": r["difficulty"],
            "next_review_at": _iso(r["next_review_at"]),
            "last_result": r["last_result"],
            "lapses": r["lapses"],
        }
        for r in rows
    }
    return {"states": [found[i] for i in ids if i in found]}


async def internal_states_page(user_id: int, page: int, page_size: int) -> dict:
    page = max(1, page)
    page_size = min(500, max(1, page_size))
    rows = await repo.states_page(user_id, page_size, (page - 1) * page_size)
    return {
        "deprecated": True,
        "deprecation_note": "改用 POST /srs/internal/states/batch",
        "states": [
            {
                "word_id": int(r["word_id"]),
                "mastery": r["mastery"],
                "next_review_at": _iso(r["next_review_at"]),
                "last_result": r["last_result"],
            }
            for r in rows
        ],
        "page": page,
        "page_size": page_size,
        "total": await repo.count_states(user_id),
    }


async def internal_reviews(
    user_id: int,
    since: datetime,
    until: datetime | None = None,
    page: int = 1,
    page_size: int = 1000,
) -> dict:
    """docs/02 §4.1：白名单字段（不含任何用户画像），闭区间，按时间升序分页。"""
    page = max(1, page)
    page_size = min(1000, max(1, page_size))
    rows = await repo.review_records_export(
        user_id, _naive_utc(since), _naive_utc(until), page_size, (page - 1) * page_size
    )
    total = await repo.count_review_records(user_id, _naive_utc(since), _naive_utc(until))
    return {
        "records": [
            {
                "word_id": int(r["word_id"]),
                "rating": r["rating"],
                "hint_level": r["hint_level"],
                "reviewed_at": _iso(r["reviewed_at"]),
                "interval_before": r["interval_before"],
                "interval_after": r["interval_after"],
                "stability_before": r["stability_before"],
                "stability_after": r["stability_after"],
            }
            for r in rows
        ],
        "page": page,
        "page_size": page_size,
        "total": total,
    }


def _naive_utc(dt: datetime | None) -> datetime | None:
    """契约里 since/until 带 Z（aware），库里列是 naive UTC —— 比较前必须落到同一基准。

    不转换直接比会抛 `can't compare offset-naive and offset-aware datetimes`，
    而且这种错只在真实请求里出现，单测很容易漏。
    """
    if dt is None:
        return None
    if dt.tzinfo is None:
        return dt
    return dt.astimezone(timezone.utc).replace(tzinfo=None)


def _iso(dt: datetime | None) -> str | None:
    """库里是 naive UTC，出参统一补 Z（docs/02：ISO8601 UTC 毫秒）。"""
    if dt is None:
        return None
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    return dt.astimezone(timezone.utc).isoformat(timespec="milliseconds").replace("+00:00", "Z")