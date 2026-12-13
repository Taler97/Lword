"""评分映射与状态派生。

规则来源：docs/03-PRD.md（三态/四档/提示覆盖）+ docs/08 D-8（掌握度只做展示）。
"""

from __future__ import annotations

#: 新词自评三态 -> FSRS 四档
SELF_EVAL_TO_RATING: dict[str, str] = {
    "unknown": "again",
    "vague": "hard",
    "known": "good",
}

#: 四档 -> FSRS-6 的整数评分（1=again 2=hard 3=good 4=easy）
RATING_TO_GRADE: dict[str, int] = {
    "again": 1,
    "hard": 2,
    "good": 3,
    "easy": 4,
}

GRADE_TO_RATING: dict[int, str] = {v: k for k, v in RATING_TO_GRADE.items()}

SELF_EVALS = tuple(SELF_EVAL_TO_RATING)
RATINGS = tuple(RATING_TO_GRADE)
HINT_LEVELS = ("none", "l1", "l2", "l3")

#: 连续"无提示答对"达到这个数才算 mastered（D-8）
MASTERED_STREAK = 3
MASTERED_STABILITY = 30.0
FAMILIAR_STABILITY = 7.0
FAMILIAR_STREAK = 2


class MappingError(ValueError):
    """枚举值不合法。"""


def self_eval_to_rating(self_eval: str) -> str:
    try:
        return SELF_EVAL_TO_RATING[self_eval]
    except KeyError:
        raise MappingError(f"self_eval 非法：{self_eval!r}，允许 {SELF_EVALS}") from None


def rating_to_grade(rating: str) -> int:
    try:
        return RATING_TO_GRADE[rating]
    except KeyError:
        raise MappingError(f"rating 非法：{rating!r}，允许 {RATINGS}") from None


def grade_to_rating(grade: int) -> str:
    try:
        return GRADE_TO_RATING[grade]
    except KeyError:
        raise MappingError(f"grade 非法：{grade!r}，允许 1..4") from None


def effective_rating(rating: str, hint_level: str = "none") -> str:
    """提示覆盖规则。

    - 用了 L3 提示 / 或用户自己判 again，一律 Again（等于没想起来）
    - 用了 L1/L2 提示还能判 good/easy，压到 Hard（给了提示就算不够熟）
    - 原本就是 hard 的保持 hard
    """
    if hint_level not in HINT_LEVELS:
        raise MappingError(f"hint_level 非法：{hint_level!r}，允许 {HINT_LEVELS}")
    if rating not in RATINGS:
        raise MappingError(f"rating 非法：{rating!r}，允许 {RATINGS}")

    if rating == "again":
        return "again"
    if hint_level == "l3":
        return "again"
    if hint_level in ("l1", "l2") and rating in ("good", "easy"):
        return "hard"
    return rating


def next_consecutive_correct(prev: int, rating: str, hint_level: str = "none") -> int:
    """连续无提示答对计数。

    只有在「无提示 + good/easy」时才累加；用了提示或判 again/hard 就清零。
    """
    if hint_level == "none" and rating in ("good", "easy"):
        return max(0, prev) + 1
    return 0


def derive_mastery(*, reviewed: bool, stability: float | None, consecutive: int) -> str:
    """展示用掌握度（D-8）。绝不参与调度。"""
    if not reviewed:
        return "new"
    s = stability or 0.0
    if consecutive >= MASTERED_STREAK and s >= MASTERED_STABILITY:
        return "mastered"
    if s >= FAMILIAR_STABILITY or consecutive >= FAMILIAR_STREAK:
        return "familiar"
    return "learning"