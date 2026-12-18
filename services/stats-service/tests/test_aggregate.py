from datetime import date, datetime, timedelta, timezone
from itertools import count
from zoneinfo import ZoneInfo

import pytest

from app import aggregate
from app.errors import ApiError
from app.srs import StateItem, StudyAttempt

_OPERATION_SEQ = count(1)


def attempt(
    word_id: str,
    at: datetime,
    stage: str = "review",
    rating: str | None = "good",
) -> StudyAttempt:
    number = next(_OPERATION_SEQ)
    return StudyAttempt(
        word_id=word_id,
        stage=stage,
        rating=rating,
        operation_id=f"00000000-0000-4000-8000-{number:012d}",
        created_at=at,
    )


def rec(word_id: str, at: datetime) -> StudyAttempt:
    return attempt(word_id, at, "first_recall", "good")


def test_local_day_boundaries_use_iana_timezone_not_utc() -> None:
    tz = ZoneInfo("Asia/Shanghai")
    attempts = [
        attempt("w_00000001", datetime(2026, 12, 15, 15, 59, 59, 999000, tzinfo=timezone.utc), "first_recall", "hard"),
        attempt("w_00000002", datetime(2026, 12, 15, 16, 0, 0, tzinfo=timezone.utc), "first_recall", "again"),
        attempt("w_00000002", datetime(2026, 12, 15, 16, 5, 0, tzinfo=timezone.utc), "review", "hard"),
    ]
    summary = aggregate.build_study_summary(attempts, tz)
    assert set(summary.days) == {date(2026, 12, 15), date(2026, 12, 16)}
    assert aggregate.day_metrics(summary, date(2026, 12, 15)) == {
        "new_learned": 1,
        "reviewed_count": 0,
        "correct_rate": None,
    }
    assert aggregate.day_metrics(summary, date(2026, 12, 16)) == {
        "new_learned": 1,
        "reviewed_count": 1,
        "correct_rate": 1.0,
    }


def test_first_recalls_count_as_new_words_even_with_again_and_not_as_reviews() -> None:
    at = datetime(2026, 12, 16, 2, 0, tzinfo=timezone.utc)
    attempts = [
        attempt("w_00000001", at, "first_recall", "again"),
        attempt("w_00000001", at + timedelta(seconds=1), "first_recall", "hard"),
        attempt("w_00000002", at + timedelta(seconds=2), "first_recall", "good"),
    ]
    summary = aggregate.build_study_summary(attempts, ZoneInfo("Asia/Shanghai"))
    assert aggregate.day_metrics(summary, date(2026, 12, 16)) == {
        "new_learned": 2,
        "reviewed_count": 0,
        "correct_rate": None,
    }


def test_learn_complete_only_marks_the_day_active() -> None:
    tz = ZoneInfo("UTC")
    at = datetime(2026, 12, 16, 2, 0, tzinfo=timezone.utc)
    attempts = [
        attempt("w_00000001", at, "learn", None),
        attempt("w_00000002", at + timedelta(seconds=1), "review", "again"),
    ]
    summary = aggregate.build_study_summary(attempts, tz)
    assert summary.active_dates == {date(2026, 12, 16)}
    assert aggregate.day_metrics(summary, date(2026, 12, 16)) == {
        "new_learned": 0,
        "reviewed_count": 1,
        "correct_rate": 0.0,
    }
    assert aggregate.current_streak(summary.active_dates, date(2026, 12, 16)) == 1


def test_quick_known_only_marks_the_day_active() -> None:
    tz = ZoneInfo("UTC")
    at = datetime(2026, 12, 16, 2, 0, tzinfo=timezone.utc)
    summary = aggregate.build_study_summary(
        [attempt("w_00000001", at, "quick_known", None)], tz
    )
    assert summary.active_dates == {date(2026, 12, 16)}
    assert aggregate.day_metrics(summary, date(2026, 12, 16)) == {
        "new_learned": 0,
        "reviewed_count": 0,
        "correct_rate": None,
    }
    assert aggregate.current_streak(summary.active_dates, date(2026, 12, 16)) == 1


def test_attempt_metrics_and_round_half_up() -> None:
    tz = ZoneInfo("UTC")
    at = datetime(2026, 12, 16, 2, 0, tzinfo=timezone.utc)
    attempts = []
    for index in range(32):
        # One hard is correct, 31 again are wrong. 1/32 == 0.03125 ->
        # HALF_UP 0.0313 (not banker's 0.0312).
        attempts.append(
            attempt(
                "w_00000001",
                at + timedelta(seconds=index),
                "review",
                "hard" if index == 0 else "again",
            )
        )
    summary = aggregate.build_study_summary(attempts, tz)
    assert aggregate.day_metrics(summary, date(2026, 12, 16))["new_learned"] == 0
    assert aggregate.day_metrics(summary, date(2026, 12, 16))["reviewed_count"] == 32
    assert aggregate.correct_rate(32, 1) == 0.0313
    assert aggregate.correct_rate(3, 2) == 0.6667
    assert aggregate.correct_rate(1, 1) == 1.0
    assert aggregate.correct_rate(0, 0) is None


def test_streak_matches_srs_today_or_yesterday_semantics() -> None:
    today = date(2026, 12, 16)
    assert aggregate.current_streak(set(), today) == 0
    assert aggregate.current_streak({today}, today) == 1
    assert aggregate.current_streak({today - timedelta(days=1)}, today) == 1
    assert aggregate.current_streak({today - timedelta(days=2)}, today) == 0
    assert aggregate.current_streak({today, today - timedelta(days=1), today - timedelta(days=2)}, today) == 3
    assert aggregate.current_streak({today - timedelta(days=1), today - timedelta(days=2), today - timedelta(days=4)}, today) == 2
    assert aggregate.current_streak({today, today - timedelta(days=2)}, today) == 1


def test_mastery_distribution_current_all_history_and_unknown_bucket() -> None:
    states = [
        StateItem("w_00000001", "mastered", "review"),
        StateItem("w_00000002", "familiar", "review"),
        StateItem("w_00000003", "learning", "learning"),
        StateItem("w_00000004", None, "learning"),
        StateItem("w_00000005", "mystery", "review"),
        StateItem("w_00000006", "learning", None),
        StateItem("w_00000007", "mastered", None),
    ]
    distribution, mastered_count = aggregate.mastery_distribution(states)
    assert distribution == {
        "learning": 1,
        "familiar": 1,
        "mastered": 1,
        "unknown": 2,
        "total": 5,
    }
    assert mastered_count == 1
    assert distribution["total"] == sum(distribution[key] for key in ("learning", "familiar", "mastered", "unknown"))


def test_dst_fall_back_keeps_local_calendar_days_distinct_from_24h_utc_buckets() -> None:
    tz = ZoneInfo("America/New_York")
    # Nov 1 2026 is the 25-hour fall-back day in this zone.
    timestamps = [
        datetime(2026, 11, 1, 3, 59, tzinfo=timezone.utc),   # Oct 31 23:59 EDT
        datetime(2026, 11, 1, 4, 30, tzinfo=timezone.utc),   # Nov 1 00:30 EDT
        datetime(2026, 11, 1, 6, 30, tzinfo=timezone.utc),   # Nov 1 01:30 EST
        datetime(2026, 11, 2, 4, 30, tzinfo=timezone.utc),   # Nov 1 23:30 EST
        datetime(2026, 11, 2, 5, 30, tzinfo=timezone.utc),   # Nov 2 00:30 EST
    ]
    attempts = [
        rec(f"w_{index:08d}", timestamp)
        for index, timestamp in enumerate(timestamps, start=1)
    ]
    summary = aggregate.build_study_summary(attempts, tz)
    assert set(summary.days) == {date(2026, 10, 31), date(2026, 11, 1), date(2026, 11, 2)}
    assert aggregate.day_metrics(summary, date(2026, 11, 1))["new_learned"] == 3


def test_resolve_timezone_falls_back_on_missing_or_invalid_header() -> None:
    assert aggregate.resolve_timezone(None, "Asia/Shanghai").key == "Asia/Shanghai"
    assert aggregate.resolve_timezone("  America/New_York  ", "Asia/Shanghai").key == "America/New_York"
    assert aggregate.resolve_timezone("Mars/Olympus", "Asia/Shanghai").key == "Asia/Shanghai"
    assert aggregate.resolve_timezone("../../etc/passwd", "Asia/Shanghai").key == "Asia/Shanghai"


def test_to_utc_ms_truncates_sub_millisecond_precision_in_utc() -> None:
    local = datetime(2026, 12, 16, 20, 20, 0, 123456, tzinfo=timezone(timedelta(hours=8)))
    value = aggregate.to_utc_ms(local)
    assert value == datetime(2026, 12, 16, 12, 20, 0, 123000, tzinfo=timezone.utc)
    with pytest.raises(ValueError):
        aggregate.to_utc_ms(datetime(2026, 12, 16, 12, 20, 0))
