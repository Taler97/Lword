"""今日任务编排测试（顺序 / 分批 / D-4 降新词量）。"""

from __future__ import annotations

from datetime import datetime

import pytest

from app.domain.ordering import (
    BACKLOG_BATCH,
    TodayItem,
    build_today,
    classify,
    effective_new_word_count,
)


def item(word_id: int, kind: str, **kw) -> TodayItem:
    return TodayItem(word_id=word_id, kind=kind, **kw)  # type: ignore[arg-type]


# ---------------------------------------------------------------------------
# D-4 新词量
# ---------------------------------------------------------------------------


@pytest.mark.parametrize(
    "configured, backlog, expected",
    [
        (20, 0, 20),
        (20, 150, 20),      # 恰好等于阈值不降
        (20, 151, 10),      # 减半
        (40, 300, 20),
        (5, 999, 5),        # 下限 5
        (6, 999, 5),        # ceil(3)=3 -> 被下限抬到 5
        (10, 999, 5),
        (11, 999, 6),       # ceil(5.5)=6
        (0, 999, 0),
    ],
)
def test_effective_new_word_count(configured: int, backlog: int, expected: int):
    assert effective_new_word_count(configured, backlog) == expected


def test_effective_new_word_count_never_negative():
    assert effective_new_word_count(-3, 0) == 0


# ---------------------------------------------------------------------------
# 编排顺序
# ---------------------------------------------------------------------------


def test_again_comes_first_then_due_then_new():
    plan = build_today(
        again=[item(1, "again", next_review_at=datetime(2026, 12, 10, 16, 0))],
        due=[item(2, "due", next_review_at=datetime(2026, 12, 11, 0, 0))],
        new=[item(3, "new", band=1)],
        configured_new_words=10,
    )
    assert [x.word_id for x in plan.items] == [1, 2, 3]
    assert [x.kind for x in plan.items] == ["again", "due", "new"]


def test_due_sorted_by_overdue():
    plan = build_today(
        again=[],
        due=[
            item(20, "due", next_review_at=datetime(2026, 12, 11, 0, 0)),
            item(10, "due", next_review_at=datetime(2026, 12, 1)),
            item(30, "due", next_review_at=datetime(2026, 12, 5)),
        ],
        new=[],
        configured_new_words=0,
    )
    assert [x.word_id for x in plan.due] == [10, 30, 20]


def test_new_sorted_by_band():
    plan = build_today(
        again=[],
        due=[],
        new=[item(1, "new", band=3), item(2, "new", band=1), item(3, "new", band=2)],
        configured_new_words=10,
    )
    assert [x.band for x in plan.new] == [1, 2, 3]


def test_new_capped_by_effective_count():
    plan = build_today(
        again=[],
        due=[],
        new=[item(i, "new", band=1) for i in range(100)],
        configured_new_words=20,
    )
    assert len(plan.new) == 20
    assert plan.new_words_effective == 20


def test_backlog_caps_due_batch_but_keeps_again():
    due = [item(i, "due", next_review_at=datetime(2026, 12, 1)) for i in range(200)]
    again = [item(900 + i, "again", next_review_at=datetime(2026, 12, 1)) for i in range(5)]
    plan = build_today(again=again, due=due, new=[], configured_new_words=0)

    assert len(plan.due) == BACKLOG_BATCH
    assert plan.deferred_due == 50
    assert len(plan.again) == 5, "昨日未通过不占复习批次额度"
    assert plan.backlog == 205
    assert plan.total == 155


def test_backlog_counts_trigger_new_word_reduction():
    due = [item(i, "due", next_review_at=datetime(2026, 12, 1)) for i in range(151)]
    plan = build_today(again=[], due=due, new=[], configured_new_words=20)
    assert plan.backlog == 151
    assert plan.new_words_effective == 10


def test_empty_day():
    plan = build_today(again=[], due=[], new=[], configured_new_words=20)
    assert plan.items == []
    assert plan.total == 0
    assert plan.deferred_due == 0


# ---------------------------------------------------------------------------
# 分类
# ---------------------------------------------------------------------------


NOW = datetime(2026, 12, 11, 13, 0)
TODAY_START = datetime(2026, 12, 10, 16, 0)


def test_classify_future_is_none():
    assert classify(
        next_review_at=datetime(2026, 12, 15),
        last_result="good",
        now=NOW,
        today_start=TODAY_START,
    ) is None


def test_classify_again_from_yesterday():
    assert classify(
        next_review_at=datetime(2026, 12, 10, 5, 0),
        last_result="again",
        now=NOW,
        today_start=TODAY_START,
    ) == "again"


def test_classify_plain_due():
    assert classify(
        next_review_at=datetime(2026, 12, 11, 0, 0),
        last_result="good",
        now=NOW,
        today_start=TODAY_START,
    ) == "due"