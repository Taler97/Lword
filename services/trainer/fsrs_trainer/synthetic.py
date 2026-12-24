"""Deterministic synthetic reviewer data for local smoke tests and dev demos.

This is NOT real user data and must never be imported as a real candidate.
It exists so the dev machine can exercise a full train run without a database.
"""

from __future__ import annotations

from datetime import datetime, timedelta, timezone
import math
import random
from typing import Iterable, Sequence

from .spec import CURVE_RETENTION, DEFAULT_WEIGHTS, RATING_TO_GRADE, VALID_GRADES

RATING_BY_GRADE = {grade: rating for rating, grade in RATING_TO_GRADE.items()}

#: A deliberately different validation target: default weights should lose to it.
SYNTHETIC_TRUE_WEIGHTS: tuple[float, ...] = (
    0.35, 1.8, 3.4, 10.0, 7.0, 1.15, 2.2, 0.1, 2.8, 0.12, 0.9,
    2.3, 0.08, 0.35, 1.0, 0.5, 2.3, 0.5, 0.1, 0.0658, 0.2,
)


def _factor(w: Sequence[float]) -> float:
    return CURVE_RETENTION ** (1.0 / (-w[20])) - 1.0


def _retrievability(t: float, s: float, w: Sequence[float]) -> float:
    if t <= 0:
        return 1.0
    return (1.0 + _factor(w) * t / s) ** (-w[20])


def _initial(grade: int, w: Sequence[float]) -> tuple[float, float]:
    s = max(w[grade - 1], 0.001)
    raw = w[4] - math.exp(w[5] * (grade - 1)) + 1.0
    return s, min(10.0, max(1.0, raw))


def _next(s: float, d: float, r: float, grade: int, w: Sequence[float]) -> tuple[float, float]:
    if grade == 1:
        s_forget = (
            w[11] * d ** (-w[12]) * ((s + 1.0) ** w[13] - 1.0)
            * math.exp((1.0 - r) * w[14])
        )
        s_short = s / math.exp(w[17] * w[18])
        s_next = min(s_forget, s_short)
    else:
        hard_penalty = w[15] if grade == 2 else 1.0
        easy_bonus = w[16] if grade == 4 else 1.0
        s_next = s * (
            1.0 + math.exp(w[8]) * (11.0 - d) * s ** (-w[9])
            * (math.exp((1.0 - r) * w[10]) - 1.0) * hard_penalty * easy_bonus
        )
    s_next = max(s_next, 0.001)
    delta = -w[6] * (grade - 3)
    damped = (10.0 - d) * delta / 9.0
    raw4 = w[4] - math.exp(w[5] * 3.0) + 1.0
    d_next = min(10.0, max(1.0, w[7] * raw4 + (1.0 - w[7]) * (d + damped)))
    return s_next, d_next


def _iso(value: datetime) -> str:
    return value.astimezone(timezone.utc).isoformat(timespec="seconds").replace("+00:00", "Z")


def make_synthetic_export(
    *,
    user_id: int = 1,
    seed: int = 20261224,
    word_count: int = 64,
    min_reviews: int = 8,
    max_reviews: int = 24,
    true_weights: Sequence[float] = SYNTHETIC_TRUE_WEIGHTS,
    start: datetime | None = None,
) -> dict:
    """Generate contract-shaped review records by simulating the FSRS equations."""
    if len(true_weights) != 21:
        raise ValueError("true_weights must have 21 entries")
    rng = random.Random(seed)
    start = start or datetime(2025, 1, 1, tzinfo=timezone.utc)
    records: list[dict] = []
    for i in range(word_count):
        word_id = f"w_syn_{i + 1:05d}"
        first_grade = rng.choices(VALID_GRADES, weights=[0.28, 0.17, 0.4, 0.15])[0]
        s, d = _initial(first_grade, true_weights)
        when = start + timedelta(days=rng.randrange(0, 90), seconds=rng.randrange(0, 86400))
        n = rng.randint(min_reviews, max_reviews)
        records.append({
            "word_id": word_id,
            "rating": RATING_BY_GRADE[first_grade],
            "hint_level": "none",
            "reviewed_at": _iso(when),
            "interval_before": None,
            "interval_after": max(1, min(36500, round(s))),
            "stability_before": None,
            "stability_after": s,
            "state_before": None,
            "state_after": "review",
            "difficulty_before": None,
            "difficulty_after": d,
            "elapsed_days": None,
            "scheduled_days": None,
            "model_kind": "universal",
            "fsrs_version": 1,
        })
        for _ in range(n - 1):
            # Review roughly when the current stability suggests, capped to keep
            # synthetic timelines overlapping across words.
            elapsed = max(1, min(60, int(round(s * rng.uniform(0.45, 1.5)))))
            r = _retrievability(elapsed, s, true_weights)
            success = rng.random() < r
            if success:
                grade = rng.choices([2, 3, 4], weights=[0.15, 0.65, 0.20])[0]
            else:
                grade = 1
            s_before, d_before = s, d
            s, d = _next(s, d, r, grade, true_weights)
            when = when + timedelta(days=elapsed)
            records.append({
                "word_id": word_id,
                "rating": RATING_BY_GRADE[grade],
                "hint_level": "none",
                "reviewed_at": _iso(when),
                "interval_before": elapsed,
                "interval_after": max(1, min(36500, round(s))),
                "stability_before": s_before,
                "stability_after": s,
                "state_before": "review",
                "state_after": "review",
                "difficulty_before": d_before,
                "difficulty_after": d,
                "elapsed_days": elapsed,
                "scheduled_days": elapsed,
                "model_kind": "universal",
                "fsrs_version": 1,
            })
    records.sort(key=lambda record: (record["reviewed_at"], record["word_id"]))
    return {
        "user_id": user_id,
        "since": _iso(start),
        "until": None,
        "records": records,
        "total": len(records),
        "synthetic": True,
    }
