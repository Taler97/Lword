"""排期测试（D-2 / D-3 / D-6）。

固定用 Asia/Shanghai（UTC+8，无夏令时），全部时刻都是 naive UTC，
与库里 `timestamp without time zone` 的口径一致。
"""

from __future__ import annotations

from datetime import datetime
from zoneinfo import ZoneInfo

import pytest

from app.domain.schedule import (
    DEFAULT_TZ,
    apply_interval,
    days_between,
    degraded_next_review,
    elapsed_days,
    local_date,
    resolve_tz,
    today_start_utc,
    tomorrow_start_utc,
    to_naive_utc,
)

CST = ZoneInfo("Asia/Shanghai")


def dt(*args) -> datetime:
    return datetime(*args)


# ---------------------------------------------------------------------------
# 次日
# ---------------------------------------------------------------------------


@pytest.mark.parametrize(
    "now_utc, expected",
    [
        # 12-11 21:00 CST -> 12-12 00:00 CST = 12-11 16:00 UTC
        (dt(2026, 12, 11, 13, 0), dt(2026, 12, 11, 16, 0)),
        # 12-11 23:59 CST -> 仍是 12-12 00:00 CST
        (dt(2026, 12, 11, 15, 59), dt(2026, 12, 11, 16, 0)),
        # 12-12 00:30 CST（跨过本地零点）-> 12-13 00:00 CST = 12-12 16:00 UTC
        (dt(2026, 12, 11, 16, 30), dt(2026, 12, 12, 16, 0)),
        # 12-11 08:00 CST -> 12-12 00:00 CST
        (dt(2026, 12, 11, 0, 0), dt(2026, 12, 11, 16, 0)),
    ],
)
def test_tomorrow_start_utc(now_utc: datetime, expected: datetime):
    assert tomorrow_start_utc(now_utc, CST) == expected


def test_tomorrow_start_is_always_midnight_local():
    from datetime import timedelta

    for hour in range(0, 24, 3):
        now = dt(2026, 12, 11, hour, 17)
        got = tomorrow_start_utc(now, CST)
        local = got.replace(tzinfo=ZoneInfo("UTC")).astimezone(CST)
        assert (local.hour, local.minute, local.second) == (0, 0, 0)
        assert local.date() == local_date(now, CST) + timedelta(days=1)


def test_today_start_utc():
    assert today_start_utc(dt(2026, 12, 11, 13, 0), CST) == dt(2026, 12, 10, 16, 0)


# ---------------------------------------------------------------------------
# 间隔应用
# ---------------------------------------------------------------------------


def test_apply_interval_counts_from_local_midnight():
    """7 天间隔 = 本地 7 天后的 00:00，不会因为晚上复习漂到深夜。"""
    got = apply_interval(dt(2026, 12, 11, 13, 0), 7, CST)
    assert got == dt(2026, 12, 17, 16, 0)  # 12-18 00:00 CST


def test_apply_interval_same_result_morning_or_evening():
    morning = apply_interval(dt(2026, 12, 11, 1, 0), 3, CST)
    evening = apply_interval(dt(2026, 12, 11, 14, 0), 3, CST)
    assert morning == evening == dt(2026, 12, 13, 16, 0)


def test_apply_interval_zero_or_negative_goes_tomorrow():
    assert apply_interval(dt(2026, 12, 11, 13, 0), 0, CST) == dt(2026, 12, 11, 16, 0)
    assert apply_interval(dt(2026, 12, 11, 13, 0), -5, CST) == dt(2026, 12, 11, 16, 0)


# ---------------------------------------------------------------------------
# 间隔天数与 elapsed
# ---------------------------------------------------------------------------


def test_elapsed_days_uses_local_date():
    # 上次 12-10 23:00 CST，现在 12-11 21:00 CST -> 1 天
    assert elapsed_days(dt(2026, 12, 10, 15, 0), dt(2026, 12, 11, 13, 0), CST) == 1


def test_elapsed_days_same_day_is_zero():
    assert elapsed_days(dt(2026, 12, 11, 2, 0), dt(2026, 12, 11, 13, 0), CST) == 0


def test_elapsed_days_none_means_never():
    assert elapsed_days(None, dt(2026, 12, 11, 13, 0), CST) is None


def test_days_between():
    assert days_between(dt(2026, 12, 11), dt(2026, 12, 18), CST) == 7
    assert days_between(None, dt(2026, 12, 18), CST) == 0


# ---------------------------------------------------------------------------
# 降级
# ---------------------------------------------------------------------------


def test_degraded_next_review_is_next_day_same_moment():
    now = dt(2026, 12, 11, 13, 0)
    assert degraded_next_review(now, CST) == dt(2026, 12, 12, 13, 0)


# ---------------------------------------------------------------------------
# 时区解析
# ---------------------------------------------------------------------------


def test_resolve_tz_falls_back_on_garbage():
    assert str(resolve_tz("Not/AZone")) == DEFAULT_TZ
    assert str(resolve_tz(None)) == DEFAULT_TZ
    assert str(resolve_tz("")) == DEFAULT_TZ


def test_resolve_tz_accepts_valid():
    assert str(resolve_tz("UTC")) == "UTC"
    assert str(resolve_tz("America/New_York")) == "America/New_York"


def test_to_naive_utc():
    aware = datetime(2026, 12, 11, 21, 0, tzinfo=CST)
    assert to_naive_utc(aware) == dt(2026, 12, 11, 13, 0)
    naive = dt(2026, 12, 11, 13, 0)
    assert to_naive_utc(naive) == naive