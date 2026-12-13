"""连续学习天数测试。"""

from __future__ import annotations

from datetime import date, timedelta

from app.domain.streak import compute_streak, is_active_today

TODAY = date(2026, 12, 11)


def d(offset: int) -> date:
    return TODAY + timedelta(days=offset)


def test_no_activity():
    assert compute_streak([], TODAY) == (0, 0)


def test_only_today():
    assert compute_streak([TODAY], TODAY) == (1, 1)


def test_consecutive_including_today():
    assert compute_streak([d(-2), d(-1), d(0)], TODAY) == (3, 3)


def test_today_not_started_still_counts_yesterday():
    """今天还没学，不该在打开 App 的瞬间把 streak 清零。"""
    assert compute_streak([d(-3), d(-2), d(-1)], TODAY) == (3, 3)


def test_gap_breaks_streak():
    assert compute_streak([d(-10), d(-3)], TODAY) == (0, 1)


def test_gap_after_yesterday_breaks():
    assert compute_streak([d(-5), d(-4), d(-2)], TODAY) == (0, 2)


def test_longest_is_historical_peak():
    days = [d(-20), d(-19), d(-18), d(-17), d(-1), d(0)]
    assert compute_streak(days, TODAY) == (2, 4)


def test_duplicates_and_unsorted():
    assert compute_streak([d(0), d(-1), d(0), d(-1), d(-2)], TODAY) == (3, 3)


def test_is_active_today():
    assert is_active_today([d(-1), d(0)], TODAY) is True
    assert is_active_today([d(-1)], TODAY) is False