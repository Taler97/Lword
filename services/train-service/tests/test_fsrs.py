"""评审 #6：FSRS-6 权重逐项护栏（LOWER/UPPER）。

数值正确性在 `test_fsrs_golden.py` 由黄金用例钉死；这里只测 `Params` 的输入校验。
"""

from __future__ import annotations

import math

import pytest

from app.fsrs import LOWER, UPPER, FSRS6_DEFAULT_WEIGHTS, FSRSInputError, Params


def test_bounds_cover_all_21_weights_and_default_weights_are_within_bounds():
    assert len(LOWER) == len(UPPER) == len(FSRS6_DEFAULT_WEIGHTS) == 21
    for index, weight in enumerate(FSRS6_DEFAULT_WEIGHTS):
        assert math.isfinite(weight)
        assert LOWER[index] <= weight <= UPPER[index], f"默认权重 weights[{index}] 越界"
    Params()  # 默认参数可直接构造（lenient 不变）


@pytest.mark.parametrize("index", range(21))
def test_each_weight_accepts_inclusive_bounds(index):
    for value in (LOWER[index], UPPER[index]):
        weights = list(FSRS6_DEFAULT_WEIGHTS)
        weights[index] = value
        Params(weights=tuple(weights))


@pytest.mark.parametrize("index", range(21))
def test_each_weight_rejects_just_outside_bounds(index):
    cases = (
        (math.nextafter(LOWER[index], -math.inf), LOWER[index], UPPER[index]),
        (math.nextafter(UPPER[index], math.inf), LOWER[index], UPPER[index]),
    )
    for value, lower, upper in cases:
        weights = list(FSRS6_DEFAULT_WEIGHTS)
        weights[index] = value
        with pytest.raises(FSRSInputError) as exc:
            Params(weights=tuple(weights))
        message = str(exc.value)
        assert f"weights[{index}]" in message
        assert f"[{lower}, {upper}]" in message


@pytest.mark.parametrize("index", [0, 4, 20])
@pytest.mark.parametrize("bad", [math.nan, math.inf, -math.inf])
def test_non_finite_weight_rejected(index, bad):
    weights = list(FSRS6_DEFAULT_WEIGHTS)
    weights[index] = bad
    with pytest.raises(FSRSInputError) as exc:
        Params(weights=tuple(weights))
    message = str(exc.value)
    assert f"weights[{index}]" in message
    assert f"[{LOWER[index]}, {UPPER[index]}]" in message


def test_all_zero_weights_rejected():
    # 旧护栏（仅 |w| 上限、无逐项下界）会放过全 0；现在在 weights[0] 处就失败
    with pytest.raises(FSRSInputError) as exc:
        Params(weights=(0.0,) * 21)
    message = str(exc.value)
    assert "weights[0]" in message
    assert f"[{LOWER[0]}, {UPPER[0]}]" in message


def test_wrong_weight_count_still_rejected():
    with pytest.raises(FSRSInputError):
        Params(weights=(0.212,) * 20)


@pytest.mark.parametrize("value", [0.0, -0.1, 1.1, math.nan, math.inf, -math.inf])
def test_desired_retention_must_be_finite_in_open_closed_range(value):
    with pytest.raises(FSRSInputError):
        Params(desired_retention=value)


@pytest.mark.parametrize("value", [1, 0.5 + 0.5])
def test_desired_retention_valid_values_accepted(value):
    assert Params(desired_retention=value).desired_retention == value


@pytest.mark.parametrize("value", [0, -1, 1.5, math.inf, -math.inf, math.nan, True, "36500"])
def test_maximum_interval_must_be_finite_positive_int(value):
    with pytest.raises(FSRSInputError):
        Params(maximum_interval=value)
