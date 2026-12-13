"""今日任务编排（GET /srs/today 的核心逻辑）。

顺序与限额来源：docs/03-PRD.md「今日学习任务」+ docs/08 D-4。
  1. 昨日未通过（again 落在今天之前）—— 最高优先，且**不占**到期复习的批次上限
  2. 到期复习（next_review_at <= now）—— 超过 150 个分批
  3. 新词 —— 受 D-4 公式调整
"""

from __future__ import annotations

import math
from dataclasses import dataclass, field
from datetime import datetime
from typing import Iterable, Literal

#: 复习积压超过这个数就分批（PRD 冻结值）
BACKLOG_BATCH = 150
#: 积压时新词量的下限
MIN_NEW_WORDS = 5

Kind = Literal["again", "due", "new"]


@dataclass(frozen=True, slots=True)
class TodayItem:
    word_id: int
    kind: Kind
    next_review_at: datetime | None = None
    overdue_days: int = 0
    band: int | None = None
    last_result: str | None = None


@dataclass(frozen=True, slots=True)
class TodayPlan:
    items: list[TodayItem]
    again: list[TodayItem] = field(default_factory=list)
    due: list[TodayItem] = field(default_factory=list)
    new: list[TodayItem] = field(default_factory=list)
    #: 因积压被推迟到明天的到期复习数
    deferred_due: int = 0
    #: 到期复习总量（含 again）
    backlog: int = 0
    new_words_effective: int = 0

    @property
    def total(self) -> int:
        return len(self.items)


def effective_new_word_count(configured: int, backlog: int) -> int:
    """D-4：积压 >150 时新词量减半，下限 5。"""
    configured = max(0, int(configured))
    if configured == 0:
        return 0
    if backlog <= BACKLOG_BATCH:
        return configured
    return max(MIN_NEW_WORDS, math.ceil(configured * 0.5))


def build_today(
    *,
    again: Iterable[TodayItem],
    due: Iterable[TodayItem],
    new: Iterable[TodayItem],
    configured_new_words: int,
    batch: int = BACKLOG_BATCH,
) -> TodayPlan:
    again_list = sorted(again, key=lambda x: (x.next_review_at or datetime.min, x.word_id))
    due_list = sorted(due, key=lambda x: (x.next_review_at or datetime.min, x.word_id))
    new_list = sorted(new, key=lambda x: (x.band or 2, x.word_id))

    backlog = len(again_list) + len(due_list)
    effective_new = effective_new_word_count(configured_new_words, backlog)

    kept_due = due_list[:batch]
    deferred = max(0, len(due_list) - batch)

    kept_new = new_list[:effective_new]

    items: list[TodayItem] = [*again_list, *kept_due, *kept_new]
    return TodayPlan(
        items=items,
        again=again_list,
        due=kept_due,
        new=kept_new,
        deferred_due=deferred,
        backlog=backlog,
        new_words_effective=effective_new,
    )


def classify(
    *,
    next_review_at: datetime | None,
    last_result: str | None,
    now: datetime,
    today_start: datetime,
) -> Kind | None:
    """判断一个学习状态今天该归到哪一类；None 表示今天不管它。"""
    if next_review_at is not None and next_review_at > now:
        return None
    if last_result == "again" and (next_review_at is None or next_review_at < today_start):
        return "again"
    if next_review_at is not None:
        return "due"
    return "due"