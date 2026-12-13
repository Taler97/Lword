"""FSRS-6 黄金用例（来源：docs/06-FSRS-参数与算法.md 的验证用例表）。

这组测试是**回归闸门**：公式或参数任何一处被改动，这里必须报红。
数值保留 4 位小数，比较用相对误差 1e-3（文档本身是 4 位小数，给了舍入余量）。
"""

from __future__ import annotations

import math

import pytest

from app.fsrs import (
    DEFAULT_PARAMS,
    FSRSInputError,
    Params,
    compute,
    compute_curve,
    initial_difficulty,
    initial_difficulty_raw,
    initial_stability,
    next_interval,
    retrievability,
)

REL = 1e-3


def close(actual: float, expected: float, rel: float = REL) -> bool:
    if expected == 0:
        return abs(actual) < 1e-6
    return abs(actual - expected) / abs(expected) <= rel


def assert_close(actual: float, expected: float, what: str = "", rel: float = REL) -> None:
    assert close(actual, expected, rel), f"{what}: 期望 {expected}，实际 {actual}"


# ---------------------------------------------------------------------------
# 常量自检
# ---------------------------------------------------------------------------


def test_decay_and_factor_match_docs():
    assert DEFAULT_PARAMS.decay == pytest.approx(-0.1542, abs=1e-12)
    assert DEFAULT_PARAMS.factor == pytest.approx(0.9803464944, rel=1e-6)


# ---------------------------------------------------------------------------
# 首评：S0 / D0
# ---------------------------------------------------------------------------


@pytest.mark.parametrize(
    "grade, expected_s0, expected_d0",
    [
        (1, 0.2120, 6.4133),   # unknown -> again
        (2, 1.2931, 5.1122),   # vague   -> hard
        (3, 2.3065, 2.1181),   # known   -> good
        (4, 8.2956, 1.0000),   # easy    -> easy（夹取后）
    ],
)
def test_initial_state_matches_docs(grade: int, expected_s0: float, expected_d0: float):
    assert_close(initial_stability(grade), expected_s0, f"S0(g={grade})")
    assert_close(initial_difficulty(grade), expected_d0, f"D0(g={grade})")


def test_initial_difficulty_raw_for_easy_is_out_of_range():
    """D0(4) 未夹取 = -4.7723 —— 这个值必须留着给难度更新用。"""
    raw = initial_difficulty_raw(4)
    assert raw < 0, "D0(4) 未夹取应当为负"
    assert raw == pytest.approx(-4.7723, rel=2e-3)


# ---------------------------------------------------------------------------
# 记忆曲线
# ---------------------------------------------------------------------------


def test_retrievability_t0_is_one():
    assert retrievability(0, 10.0) == 1.0


def test_retrievability_matches_docs():
    # 起始 S=2.3065, t=1 -> 0.9468
    assert_close(retrievability(1, 2.3065), 0.9468, "R(t=1,S=2.3065)")
    # S=10, D=3, t=2 -> 0.9728
    assert_close(retrievability(2, 10.0), 0.9728, "R(t=2,S=10)")
    # 边界：S=10, D=3, t=30 -> 0.8094
    assert_close(retrievability(30, 10.0), 0.8094, "R(t=30,S=10)")
    # 边界：S=100, D=2.5, t=200 -> 0.8459
    assert_close(retrievability(200, 100.0), 0.8459, "R(t=200,S=100)")


# ---------------------------------------------------------------------------
# 复习：S' / D' / I（起始 S=2.3065, D=2.1178, t=1）
# ---------------------------------------------------------------------------

START_S = 2.3065
START_D = 2.1178
ELAPSED = 1


@pytest.mark.parametrize(
    "rating, expected_s, expected_d, expected_i",
    [
        (1, 0.5713, 7.3944, 1),    # again
        (2, 5.3189, 4.7527, 5),    # hard
        (3, 7.3155, 2.1109, 7),    # good
        (4, 11.6878, 1.0000, 12),  # easy
    ],
)
def test_next_state_matches_docs(rating: int, expected_s: float, expected_d: float, expected_i: int):
    r = compute(stability=START_S, difficulty=START_D, elapsed_days=ELAPSED, rating=rating)
    assert_close(r.stability, expected_s, f"S'(g={rating})")
    assert_close(r.difficulty, expected_d, f"D'(g={rating})")
    assert r.interval == expected_i, f"I(g={rating}) 期望 {expected_i}，实际 {r.interval}"


def test_retrievability_reported_for_review():
    r = compute(stability=START_S, difficulty=START_D, elapsed_days=ELAPSED, rating=3)
    assert_close(r.retrievability, 0.9468, "compute 返回的 R")


# ---------------------------------------------------------------------------
# 边界场景
# ---------------------------------------------------------------------------


@pytest.mark.parametrize(
    "s, d, t, grade, expected_s, expected_d, expected_i",
    [
        (10.0, 3.0, 2, 3, 17.7671, 2.9922, 18),    # 短期
        (10.0, 3.0, 30, 3, 68.0768, 2.9922, 68),   # 长期
        (100.0, 2.5, 200, 3, 434.9462, None, 435),  # 超长期（D' 文档未给，跳过）
    ],
)
def test_boundary_cases(s, d, t, grade, expected_s, expected_d, expected_i):
    r = compute(stability=s, difficulty=d, elapsed_days=t, rating=grade)
    assert_close(r.stability, expected_s, f"S'(S={s},t={t})")
    if expected_d is not None:
        assert_close(r.difficulty, expected_d, f"D'(S={s},t={t})")
    assert r.interval == expected_i, f"I(S={s},t={t}) 期望 {expected_i}，实际 {r.interval}"


def test_elapsed_zero_is_allowed_and_r_is_one():
    r = compute(stability=2.3065, difficulty=2.1178, elapsed_days=0, rating=3)
    assert r.retrievability == 1.0
    assert r.stability > 0


def test_first_learning_via_compute():
    r = compute(stability=None, difficulty=None, elapsed_days=None, rating=3)
    assert_close(r.stability, 2.3065, "首评 S0")
    assert_close(r.difficulty, 2.1181, "首评 D0")
    assert r.retrievability == 1.0


# ---------------------------------------------------------------------------
# 单调性与不变量
# ---------------------------------------------------------------------------


def test_higher_rating_never_yields_shorter_interval():
    curve = compute_curve(stability=START_S, difficulty=START_D, elapsed_days=ELAPSED)
    intervals = [curve[g].interval for g in (1, 2, 3, 4)]
    assert intervals == sorted(intervals), f"间隔应随评分单调不减，实际 {intervals}"


def test_stability_never_below_floor():
    r = compute(stability=0.002, difficulty=9.9, elapsed_days=365, rating=1)
    assert r.stability >= 0.001
    assert r.interval >= 1


def test_difficulty_stays_in_range():
    d = 1.0
    for grade in (1, 2, 3, 4) * 20:
        r = compute(stability=5.0, difficulty=d, elapsed_days=3, rating=grade)
        assert 1.0 <= r.difficulty <= 10.0, f"D' 越界：{r.difficulty}"
        d = r.difficulty


def test_interval_is_clamped_to_maximum():
    p = Params(maximum_interval=100)
    assert next_interval(1000.0, p) == 100
    assert next_interval(0.0, p) == 1


def test_invalid_rating_rejected():
    with pytest.raises(FSRSInputError):
        compute(stability=1.0, difficulty=3.0, elapsed_days=1, rating=5)


def test_invalid_params_rejected():
    with pytest.raises(FSRSInputError):
        Params(weights=(1.0, 2.0))
    with pytest.raises(FSRSInputError):
        Params(desired_retention=1.5)


def test_desired_retention_changes_interval():
    """dr 从 0.9 提到 0.95 应当让间隔变短（要求记得更牢 -> 更早复习）。"""
    base = compute(stability=10.0, difficulty=3.0, elapsed_days=2, rating=3)
    strict = compute(
        stability=10.0, difficulty=3.0, elapsed_days=2, rating=3,
        params=Params(desired_retention=0.95),
    )
    assert strict.interval < base.interval
    assert math.isclose(strict.stability, base.stability, rel_tol=1e-9)