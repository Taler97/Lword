"""评分映射与提示覆盖测试（PRD 三态/四档/提示规则 + D-8）。"""

from __future__ import annotations

import pytest

from app.domain.mapping import (
    MappingError,
    derive_mastery,
    effective_rating,
    next_consecutive_correct,
    rating_to_grade,
    self_eval_to_rating,
)


def test_self_eval_three_states():
    assert self_eval_to_rating("unknown") == "again"
    assert self_eval_to_rating("vague") == "hard"
    assert self_eval_to_rating("known") == "good"


def test_self_eval_rejects_garbage():
    with pytest.raises(MappingError):
        self_eval_to_rating("easy")  # 三态里没有 easy


def test_rating_to_grade_roundtrip():
    for rating, grade in (("again", 1), ("hard", 2), ("good", 3), ("easy", 4)):
        assert rating_to_grade(rating) == grade


# ---------------------------------------------------------------------------
# 提示覆盖
# ---------------------------------------------------------------------------


@pytest.mark.parametrize(
    "rating, hint, expected",
    [
        ("good", "none", "good"),
        ("easy", "none", "easy"),
        ("hard", "none", "hard"),
        ("again", "none", "again"),
        # 给了 L1/L2 提示还把 good/easy 压成 hard
        ("good", "l1", "hard"),
        ("easy", "l1", "hard"),
        ("good", "l2", "hard"),
        ("easy", "l2", "hard"),
        # L3 = 直接给了答案，一律 again
        ("good", "l3", "again"),
        ("easy", "l3", "again"),
        ("hard", "l3", "again"),
        # 自己判 again 的，给不给提示都是 again
        ("again", "l1", "again"),
        ("again", "l3", "again"),
        # 本来 hard 的保持 hard
        ("hard", "l1", "hard"),
        ("hard", "l2", "hard"),
    ],
)
def test_effective_rating(rating: str, hint: str, expected: str):
    assert effective_rating(rating, hint) == expected


def test_effective_rating_rejects_bad_hint():
    with pytest.raises(MappingError):
        effective_rating("good", "l4")


# ---------------------------------------------------------------------------
# 连续无提示答对
# ---------------------------------------------------------------------------


def test_consecutive_increments_only_on_clean_correct():
    assert next_consecutive_correct(2, "good") == 3
    assert next_consecutive_correct(2, "easy") == 3
    assert next_consecutive_correct(2, "hard") == 0
    assert next_consecutive_correct(2, "again") == 0
    assert next_consecutive_correct(2, "good", "l1") == 0


def test_consecutive_never_negative():
    assert next_consecutive_correct(-5, "again") == 0


# ---------------------------------------------------------------------------
# 掌握度（仅展示）
# ---------------------------------------------------------------------------


def test_mastery_new_when_never_reviewed():
    assert derive_mastery(reviewed=False, stability=None, consecutive=0) == "new"
    assert derive_mastery(reviewed=False, stability=100, consecutive=9) == "new"


def test_mastery_levels():
    assert derive_mastery(reviewed=True, stability=1.0, consecutive=0) == "learning"
    assert derive_mastery(reviewed=True, stability=8.0, consecutive=0) == "familiar"
    assert derive_mastery(reviewed=True, stability=1.0, consecutive=2) == "familiar"
    assert derive_mastery(reviewed=True, stability=30.0, consecutive=3) == "mastered"
    # 稳定度够但连续不够，不能算 mastered
    assert derive_mastery(reviewed=True, stability=100.0, consecutive=2) == "familiar"
    # 连续够但稳定度不够，也不能算 mastered
    assert derive_mastery(reviewed=True, stability=10.0, consecutive=5) == "familiar"