"""排期计算：次日、间隔应用、降级（D-2 / D-3 / D-6）。

所有时间函数都要求传入 now_utc 与 tz，不读系统时钟 —— 可测。
"""

from __future__ import annotations

from datetime import date, datetime, time, timedelta, timezone, tzinfo
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

DEFAULT_TZ = "Asia/Shanghai"
#: 没有 tzdata 时的最后兜底（Windows 不自带 IANA 库，见 requirements.txt 的 tzdata）
_FALLBACK_OFFSET = timezone(timedelta(hours=8), "UTC+08:00")


class TzError(ValueError):
    pass


def resolve_tz(name: str | None) -> tzinfo:
    """解析时区。非法/缺 tzdata 时逐级回落，**绝不因为时区问题让请求失败**。"""
    for candidate in (name, DEFAULT_TZ):
        if not candidate:
            continue
        try:
            return ZoneInfo(candidate)
        except (ZoneInfoNotFoundError, ValueError, KeyError):
            continue
    return _FALLBACK_OFFSET


def local_date(now_utc: datetime, tz: tzinfo) -> date:
    return _as_utc(now_utc).astimezone(tz).date()


def local_date_from_request(now_utc: datetime, tz_name: str | None) -> date:
    return local_date(now_utc, resolve_tz(tz_name))


def tomorrow_start_utc(now_utc: datetime, tz: tzinfo) -> datetime:
    """用户本地「次日 00:00」对应的 UTC 时刻（D-2）。

    返回 naive UTC datetime —— 与库里 `timestamp without time zone` 对齐。
    """
    local_now = _as_utc(now_utc).astimezone(tz)
    next_day = local_now.date() + timedelta(days=1)
    next_local = datetime.combine(next_day, time(0, 0), tzinfo=tz)
    return next_local.astimezone(timezone.utc).replace(tzinfo=None)


def today_start_utc(now_utc: datetime, tz: tzinfo) -> datetime:
    """用户本地「今天 00:00」对应的 UTC naive 时间。"""
    local_now = _as_utc(now_utc).astimezone(tz)
    start_local = datetime.combine(local_now.date(), time(0, 0), tzinfo=tz)
    return start_local.astimezone(timezone.utc).replace(tzinfo=None)


def to_naive_utc(dt: datetime) -> datetime:
    """带时区的 datetime -> naive UTC；naive 的原样返回（约定库里存的就是 UTC）。"""
    if dt.tzinfo is None:
        return dt
    return dt.astimezone(timezone.utc).replace(tzinfo=None)


def apply_interval(reviewed_at: datetime, interval_days: int, tz: tzinfo) -> datetime:
    """按 FSRS 给的间隔算出下次复习时刻（UTC naive）。

    语义：interval_days 是"天数"，从**本次复习所在本地日的 00:00** 起算，
    这样 7 天间隔永远是同一时刻的本地清晨，不会因为晚上复习而漂到深夜。
    """
    if interval_days < 1:
        return tomorrow_start_utc(reviewed_at, tz)
    base = today_start_utc(reviewed_at, tz)
    return base + timedelta(days=interval_days)


def degraded_next_review(now_utc: datetime, tz: tzinfo) -> datetime:
    """降级：次日同一时刻（docs/07 降级策略表）。"""
    return to_naive_utc(now_utc) + timedelta(days=1)


def elapsed_days(last_reviewed_at: datetime | None, now_utc: datetime, tz: tzinfo) -> int | None:
    """距上次复习的**本地日**天数。None 表示从未复习。"""
    if last_reviewed_at is None:
        return None
    last = to_naive_utc(last_reviewed_at).replace(tzinfo=timezone.utc).astimezone(tz)
    now_local = to_naive_utc(now_utc).replace(tzinfo=timezone.utc).astimezone(tz)
    return max(0, (now_local.date() - last.date()).days)


def days_between(a: datetime | None, b: datetime | None, tz: tzinfo) -> int:
    """两个时刻之间相差几个本地日（用于 interval_before/after 落库）。"""
    if a is None or b is None:
        return 0
    la = to_naive_utc(a).replace(tzinfo=timezone.utc).astimezone(tz).date()
    lb = to_naive_utc(b).replace(tzinfo=timezone.utc).astimezone(tz).date()
    return max(0, (lb - la).days)


def _as_utc(dt: datetime) -> datetime:
    if dt.tzinfo is None:
        return dt.replace(tzinfo=timezone.utc)
    return dt