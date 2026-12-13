"""连续学习天数（streak）。

口径（docs/03-PRD.md）：一个自然日内只要有**一次新词提交或一次复习提交**就算"打卡"。
按用户本地日算，不按 UTC 日算 —— 否则东八区用户在 23:30 学完会被算到"昨天"。
"""

from __future__ import annotations

from datetime import date, timedelta
from typing import Iterable


def compute_streak(active_dates: Iterable[date], today: date) -> tuple[int, int]:
    """返回 (当前连续天数, 历史最长连续天数)。

    当前连续天数在今天没打卡时，仍然认「昨天」为锚点 ——
    因为用户可能今天还没开始学，不该在打开 App 的瞬间把 streak 清零。
    """
    days = {d for d in active_dates if d is not None}
    if not days:
        return 0, 0

    anchor: date | None = None
    if today in days:
        anchor = today
    elif (today - timedelta(days=1)) in days:
        anchor = today - timedelta(days=1)

    current = 0
    cursor = anchor
    while cursor is not None and cursor in days:
        current += 1
        cursor -= timedelta(days=1)

    longest = 0
    run = 0
    prev: date | None = None
    for d in sorted(days):
        if prev is not None and d == prev + timedelta(days=1):
            run += 1
        else:
            run = 1
        longest = max(longest, run)
        prev = d

    return current, longest


def is_active_today(active_dates: Iterable[date], today: date) -> bool:
    return today in set(active_dates)