"""Pure aggregation rules for stats P0 metrics."""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import date, datetime, timedelta, timezone
from decimal import ROUND_HALF_UP, Decimal
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

from app.errors import ApiError


@dataclass(slots=True)
class DayCounts:
    new_words: set[str] = field(default_factory=set)
    reviewed_count: int = 0
    correct_count: int = 0


@dataclass(slots=True)
class StudySummary:
    days: dict[date, DayCounts] = field(default_factory=dict)
    active_dates: set[date] = field(default_factory=set)


def resolve_timezone(header_value: str | None, default_tz: str) -> ZoneInfo:
    """Use an explicit IANA name when valid, otherwise the configured default."""
    candidate = (header_value or "").strip()
    try:
        return ZoneInfo(candidate) if candidate else ZoneInfo(default_tz)
    except (ZoneInfoNotFoundError, ValueError, OSError):
        try:
            return ZoneInfo(default_tz)
        except (ZoneInfoNotFoundError, ValueError, OSError) as exc:
            raise ApiError(500, 90001, "stats-service 默认时区配置无效") from exc


def build_study_summary(attempts: list, tz: ZoneInfo) -> StudySummary:
    """Aggregate accepted v2 actions by local date.

    A first recall counts as a new word even when remembered with "again"; only
    review-stage actions count toward reviewed_count and correct_rate. Every
    accepted action, including learn-complete and quick-known, marks its local
    day active; quick-known adds no new/reviewed counters.
    """
    summary = StudySummary()
    for attempt in attempts:
        local_date = attempt.created_at.astimezone(tz).date()
        day = summary.days.get(local_date)
        if day is None:
            day = DayCounts()
            summary.days[local_date] = day
        summary.active_dates.add(local_date)
        if attempt.stage == "first_recall":
            day.new_words.add(attempt.word_id)
        elif attempt.stage == "review":
            day.reviewed_count += 1
            if attempt.rating != "again":
                day.correct_count += 1
    return summary


def correct_rate(reviewed_count: int, correct_count: int) -> float | None:
    if reviewed_count == 0:
        return None
    rate = Decimal(correct_count) / Decimal(reviewed_count)
    rounded = rate.quantize(Decimal("0.0001"), rounding=ROUND_HALF_UP)
    return float(rounded)


def day_metrics(summary: StudySummary, day: date) -> dict[str, int | float | None]:
    counts = summary.days.get(day)
    if counts is None:
        return {"new_learned": 0, "reviewed_count": 0, "correct_rate": None}
    return {
        "new_learned": len(counts.new_words),
        "reviewed_count": counts.reviewed_count,
        "correct_rate": correct_rate(counts.reviewed_count, counts.correct_count),
    }


def current_streak(active_dates: set[date], today: date) -> int:
    """SRS streak semantics: count back from today, else from yesterday, else zero."""
    cursor = today if today in active_dates else today - timedelta(days=1)
    if cursor not in active_dates:
        return 0
    count = 0
    while cursor in active_dates:
        count += 1
        cursor -= timedelta(days=1)
    return count


def mastery_distribution(states: list) -> tuple[dict[str, int], int]:
    """Current all-history mastery counts for learned (fsrs_state non-null) states."""
    result = {"learning": 0, "familiar": 0, "mastered": 0, "unknown": 0}
    for state in states:
        if state.fsrs_state is None:
            continue
        mastery = state.mastery
        if mastery in ("learning", "familiar", "mastered"):
            result[mastery] += 1
        else:
            result["unknown"] += 1
    result["total"] = sum(result.values())
    return result, result["mastered"]


def to_utc_ms(value: datetime) -> datetime:
    if value.tzinfo is None:
        raise ValueError("computed_at must be timezone-aware")
    value = value.astimezone(timezone.utc)
    return value.replace(microsecond=(value.microsecond // 1000) * 1000)
