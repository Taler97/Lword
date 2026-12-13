"""内存版 repo / clients：没有 PostgreSQL 时也能把编排逻辑跑一遍。

存在的意义：service.py 里的顺序、事务边界、降级分支，只有真正跑过才算数。
"""

from __future__ import annotations

import uuid
from datetime import date, datetime, timedelta
from types import SimpleNamespace
from typing import Any

from app.clients import ComputeOutcome

REPO_FUNCTIONS = [
    "list_books_for_user",
    "get_book",
    "book_word_count",
    "learned_words_in_book",
    "get_user_book",
    "upsert_user_book",
    "current_book_id",
    "due_states",
    "book_candidates",
    "seen_word_ids",
    "get_or_create_draw",
    "fetch_one_draw_id",
    "add_draw_words",
    "draw_words",
    "mark_draw_word",
    "create_session",
    "get_session",
    "set_session_cursor",
    "get_state",
    "upsert_state",
    "insert_new_word_record",
    "insert_review_record",
    "activity_dates",
    "notebook_list",
    "notebook_count",
    "notebook_add",
    "notebook_remove",
    "states_batch",
    "states_page",
    "count_states",
    "review_records_export",
    "count_review_records",
]


def utcnow() -> datetime:
    from datetime import timezone

    return datetime.now(timezone.utc).replace(tzinfo=None)


class FakeRepo:
    def __init__(self) -> None:
        self.books: dict[int, dict] = {}
        self.book_words: list[dict] = []
        self.user_books: dict[tuple[int, int], dict] = {}
        self.draws: dict[tuple[int, date], dict] = {}
        self.draw_word_rows: dict[int, list[dict]] = {}
        self.states: dict[tuple[int, int], dict] = {}
        self.sessions: dict[str, dict] = {}
        self.new_records: list[dict] = []
        self.reviews: list[dict] = []
        self.notebook: dict[tuple[int, int], dict] = {}
        self._seq = 1

    # -- 构造测试数据 ------------------------------------------------------

    def seed_book(self, book_id: int = 1, per_band: tuple[int, int, int] = (150, 90, 60)) -> None:
        total = sum(per_band)
        self.books[book_id] = {
            "id": book_id,
            "name": "四级核心词",
            "description": "test",
            "total_count": total,
            "category": "cet4",
            "difficulty": "easy",
        }
        word_id = 1
        for band, size in zip((1, 2, 3), per_band):
            for _ in range(size):
                self.book_words.append(
                    {"book_id": book_id, "word_id": word_id, "freq_band": band}
                )
                word_id += 1

    # -- 词书 --------------------------------------------------------------

    async def list_books_for_user(
        self, user_id: int, category: str | None = None, limit: int = 100
    ) -> list[dict]:
        out: list[dict] = []
        for b in self.books.values():
            if category is not None and b["category"] != category:
                continue
            ub = self.user_books.get((user_id, b["id"]))
            learned = self.learned_words_in_book_sync(user_id, b["id"])
            out.append(
                {
                    **b,
                    "total_count": self.book_word_count_sync(b["id"]),
                    "learned_count": learned,
                    "is_current": bool(ub["is_current"]) if ub else False,
                    "joined": ub is not None,
                }
            )
        return out[:limit]

    async def book_word_count(self, book_id: int) -> int:
        return self.book_word_count_sync(book_id)

    async def learned_words_in_book(self, user_id: int, book_id: int) -> int:
        return self.learned_words_in_book_sync(user_id, book_id)

    def book_word_count_sync(self, book_id: int) -> int:
        return sum(1 for r in self.book_words if r["book_id"] == book_id)

    def learned_words_in_book_sync(self, user_id: int, book_id: int) -> int:
        words = {r["word_id"] for r in self.book_words if r["book_id"] == book_id}
        return sum(
            1
            for (uid, wid), st in self.states.items()
            if uid == user_id and wid in words and st.get("mastery") != "new"
        )

    async def get_book(self, book_id: int) -> dict | None:
        return self.books.get(book_id)

    async def get_user_book(self, user_id: int, book_id: int) -> dict | None:
        return self.user_books.get((user_id, book_id))

    async def upsert_user_book(self, user_id: int, book_id: int, make_current: bool = True) -> dict:
        if make_current:
            for ub in self.user_books.values():
                if ub["user_id"] == user_id:
                    ub["is_current"] = False
        row = self.user_books.get((user_id, book_id))
        if row is None:
            row = {
                "user_id": user_id,
                "book_id": book_id,
                "is_current": make_current,
                "progress": 0,
            }
            self.user_books[(user_id, book_id)] = row
        row["is_current"] = make_current or row["is_current"]
        return row

    async def current_book_id(self, user_id: int) -> dict | None:
        for ub in self.user_books.values():
            if ub["user_id"] == user_id and ub["is_current"]:
                return {"book_id": ub["book_id"]}
        return None

    # -- 抽词 --------------------------------------------------------------

    async def book_candidates(self, book_id: int) -> list[dict]:
        return [
            {"word_id": r["word_id"], "freq_band": r["freq_band"]}
            for r in self.book_words
            if r["book_id"] == book_id
        ]

    async def seen_word_ids(self, user_id: int) -> set[int]:
        seen = {w for (u, w) in self.states if u == user_id}
        for words in self.draw_word_rows.values():
            for row in words:
                if row["status"] == "skipped":
                    seen.add(int(row["word_id"]))
        return seen

    async def get_or_create_draw(self, user_id: int, draw_date: date) -> int:
        key = (user_id, draw_date)
        if key not in self.draws:
            self.draws[key] = {"id": self._seq, "user_id": user_id, "draw_date": draw_date}
            self.draw_word_rows[self._seq] = []
            self._seq += 1
        return self.draws[key]["id"]

    async def fetch_one_draw_id(self, user_id: int, draw_date: date) -> dict | None:
        row = self.draws.get((user_id, draw_date))
        return {"id": row["id"]} if row else None

    async def add_draw_words(self, draw_id: int, words: list[tuple[int, int | None]]) -> None:
        for word_id, band in words:
            self.draw_word_rows[draw_id].append(
                {"word_id": word_id, "freq_band": band, "status": "pending"}
            )

    async def draw_words(self, draw_id: int) -> list[dict]:
        return list(self.draw_word_rows.get(draw_id, []))

    async def mark_draw_word(self, draw_id: int, word_id: int, status: str) -> None:
        for row in self.draw_word_rows.get(draw_id, []):
            if int(row["word_id"]) == word_id:
                row["status"] = status

    # -- 会话 --------------------------------------------------------------

    async def create_session(
        self, user_id: int, kind: str, word_ids: list[int], ttl_hours: int = 12
    ) -> dict:
        uid = uuid.uuid4().hex
        self.sessions[uid] = {
            "session_uid": uid,
            "user_id": user_id,
            "kind": kind,
            "word_ids": list(word_ids),
            "cursor": 0,
            "expires_at": utcnow() + timedelta(hours=ttl_hours),
        }
        return self.sessions[uid]

    async def get_session(self, session_uid: str) -> dict | None:
        return self.sessions.get(session_uid)

    async def set_session_cursor(self, session_uid: str, cursor: int) -> None:
        self.sessions[session_uid]["cursor"] = cursor

    # -- 学习状态 ----------------------------------------------------------

    async def get_state(self, user_id: int, word_id: int) -> dict | None:
        return self.states.get((user_id, word_id))

    async def upsert_state(self, **kwargs: Any) -> None:
        key = (kwargs["user_id"], kwargs["word_id"])
        row = self.states.setdefault(
            key, {"user_id": kwargs["user_id"], "word_id": kwargs["word_id"]}
        )
        row.update(kwargs)

    async def due_states(self, user_id: int, now: datetime) -> list[dict]:
        out = [
            s
            for (u, _), s in self.states.items()
            if u == user_id
            and s.get("next_review_at") is not None
            and s["next_review_at"] <= now
        ]
        return sorted(out, key=lambda s: s["next_review_at"])

    async def insert_new_word_record(self, user_id: int, word_id: int, self_eval: str) -> None:
        self.new_records.append(
            {"user_id": user_id, "word_id": word_id, "self_eval": self_eval, "at": utcnow()}
        )

    async def insert_review_record(self, **kwargs: Any) -> None:
        self.reviews.append({**kwargs, "at": kwargs.get("reviewed_at") or utcnow()})

    async def activity_dates(self, user_id: int) -> list[datetime]:
        stamps = [r["at"] for r in self.new_records if r["user_id"] == user_id]
        stamps += [r["at"] for r in self.reviews if r["user_id"] == user_id]
        return sorted(stamps)

    async def review_records_since(self, user_id: int, since: datetime) -> list[dict]:
        return [r for r in self.reviews if r["user_id"] == user_id and r["at"] >= since]

    async def review_records_export(
        self,
        user_id: int,
        since: datetime,
        until: datetime | None,
        limit: int,
        offset: int,
    ) -> list[dict]:
        rows = [
            r
            for r in self.reviews
            if r["user_id"] == user_id
            and r["at"] >= since
            and (until is None or r["at"] < until)
        ]
        return rows[offset : offset + limit]

    async def count_review_records(
        self, user_id: int, since: datetime, until: datetime | None
    ) -> int:
        return sum(
            1
            for r in self.reviews
            if r["user_id"] == user_id
            and r["at"] >= since
            and (until is None or r["at"] < until)
        )

    async def count_states(self, user_id: int) -> int:
        return sum(1 for (u, _) in self.states if u == user_id)

    async def states_batch(self, user_id: int, word_ids: list[int]) -> list[dict]:
        return [self.states[(user_id, w)] for w in word_ids if (user_id, w) in self.states]

    async def states_page(self, user_id: int, limit: int, offset: int) -> list[dict]:
        rows = [s for (u, _), s in self.states.items() if u == user_id]
        return rows[offset : offset + limit]

    # -- 生词本 ------------------------------------------------------------

    async def notebook_list(
        self, user_id: int, limit: int, offset: int, source: str | None = None
    ) -> list[dict]:
        rows = [
            r
            for (u, _), r in self.notebook.items()
            if u == user_id and not r["removed_at"] and (source is None or r["source"] == source)
        ]
        return rows[offset : offset + limit]

    async def notebook_count(self, user_id: int, source: str | None = None) -> int:
        rows = [
            r
            for (u, _), r in self.notebook.items()
            if u == user_id and not r["removed_at"] and (source is None or r["source"] == source)
        ]
        return len(rows)

    async def notebook_add(self, user_id: int, word_id: int, source: str) -> dict:
        row = self.notebook.get((user_id, word_id))
        if row is None:
            row = {
                "user_id": user_id,
                "word_id": word_id,
                "source": source,
                "added_at": utcnow(),
                "removed_at": None,
            }
            self.notebook[(user_id, word_id)] = row
        row["source"] = source
        row["removed_at"] = None
        return row

    async def notebook_remove(self, user_id: int, word_id: int) -> bool:
        row = self.notebook.get((user_id, word_id))
        if row is None or row["removed_at"] is not None:
            return False
        row["removed_at"] = utcnow()
        return True


class FakeClients:
    """可切换成"超时"的 compute 下游，用来覆盖降级分支。"""

    #: compute 接口的 rating 是 1..4（again/hard/good/easy），不是字符串
    INTERVALS = {1: 1, 2: 3, 3: 7, 4: 15}

    def __init__(self, daily_new_words: int = 20) -> None:
        self.degrade = False
        self.calls: list[dict] = []
        self._settings = SimpleNamespace(
            daily_new_words=daily_new_words,
            hint_enabled=True,
            model_kind="universal",
            source="default",
        )

    async def get_user_settings(self, user_id: int) -> Any:
        return self._settings

    async def compute_interval(self, **kwargs: Any) -> ComputeOutcome:
        self.calls.append(kwargs)
        if self.degrade:
            # 真实 clients.compute_interval 会把超时折成 degraded=True，这里对齐契约
            return ComputeOutcome(
                stability=None,
                difficulty=None,
                interval=None,
                model_kind="universal",
                degraded=True,
                reason="timeout",
            )
        rating = kwargs["rating"]
        interval = self.INTERVALS[rating]
        return ComputeOutcome(
            stability=float(interval) * 1.5,
            difficulty=5.0,
            interval=interval,
            model_kind="universal",
            degraded=False,
        )