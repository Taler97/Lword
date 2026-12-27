"""FSRS-6 算法实现。

本文件是**全系统唯一**的 FSRS 公式实现处（红线：srs-service 不许出现任何 FSRS 公式）。
公式与参数来源：docs/core/06-fsrs.md，验证用该文档的黄金用例表。

设计约束：
  1. 纯函数，不碰数据库、不碰网络、不读时钟（时间一律由调用方传入）。
  2. 给定输入必然给定输出 —— 便于回归测试与重放。
  3. 所有数值夹取（clamp）显式写出，不用隐式 max/min 混在表达式里。
"""

from __future__ import annotations

import math
from dataclasses import dataclass
from typing import Iterable

# ---------------------------------------------------------------------------
# 常量
# ---------------------------------------------------------------------------

#: FSRS-6 默认权重 w0..w20（docs/core/06 表 1，2026-06-01 版本）
FSRS6_DEFAULT_WEIGHTS: tuple[float, ...] = (
    0.212, 1.2931, 2.3065, 8.2956, 6.4133, 0.8334, 3.0194, 0.001,
    1.8722, 0.1666, 0.796, 1.4835, 0.0614, 0.2629, 1.6483, 0.6014,
    1.8729, 0.5425, 0.0912, 0.0658, 0.1542,
)

#: py-fsrs 的 FSRS-6 逐项权重下界/上界（docs/core/02 §5.2、docs/core/07 §4 引用的就是这组）。
#: 越界（含 NaN/Inf）直接拒绝，不做 clamp。
LOWER = (
    0.001, 0.001, 0.001, 0.001, 1.0, 0.001, 0.001, 0.001, 0.0, 0.0, 0.001,
    0.001, 0.001, 0.001, 0.0, 0.0, 1.0, 0.0, 0.0, 0.0, 0.1,
)
UPPER = (
    100.0, 100.0, 100.0, 100.0, 10.0, 4.0, 4.0, 0.75, 4.5, 0.8, 3.5,
    5.0, 0.25, 0.9, 4.0, 1.0, 6.0, 2.0, 2.0, 0.8, 0.8,
)

MIN_STABILITY = 0.001
MIN_DIFFICULTY = 1.0
MAX_DIFFICULTY = 10.0

#: 记忆曲线的标定记忆率：**固定 0.9，不随 desired_retention 变化**。
#: 语义是"当 t == S 时召回率恰好 90%"，这是稳定度的定义，与用户想要多牢无关。
#: 用户的 desired_retention 只参与"稳定度 -> 间隔天数"的换算。
CURVE_RETENTION = 0.9

VALID_GRADES = (1, 2, 3, 4)  # again / hard / good / easy


class FSRSInputError(ValueError):
    """调用方给了不合法输入（不是算法失败，是参数错）。"""


@dataclass(frozen=True, slots=True)
class Params:
    """一组 FSRS 参数。不可变，便于安全共享。"""

    weights: tuple[float, ...] = FSRS6_DEFAULT_WEIGHTS
    desired_retention: float = 0.9
    maximum_interval: int = 36500
    enable_fuzzing: bool = False

    def __post_init__(self) -> None:
        if len(self.weights) != 21:
            raise FSRSInputError(f"weights 必须有 21 个，实际 {len(self.weights)}")
        for index, weight in enumerate(self.weights):
            lower, upper = LOWER[index], UPPER[index]
            try:
                valid = math.isfinite(weight) and lower <= weight <= upper
            except TypeError:
                valid = False
            if not valid:
                raise FSRSInputError(
                    f"weights[{index}] 必须是 [{lower}, {upper}] 内的有限数，实际 {weight!r}"
                )
        try:
            retention_ok = math.isfinite(self.desired_retention) and 0.0 < self.desired_retention <= 1.0
        except TypeError:
            retention_ok = False
        if not retention_ok:
            raise FSRSInputError(
                f"desired_retention 必须是 (0,1] 内的有限数，实际 {self.desired_retention!r}"
            )
        if (
            isinstance(self.maximum_interval, bool)
            or not isinstance(self.maximum_interval, int)
            or self.maximum_interval < 1
        ):
            raise FSRSInputError(
                f"maximum_interval 必须是 >=1 的有限整数，实际 {self.maximum_interval!r}"
            )

    @property
    def decay(self) -> float:
        """衰减指数 DECAY = -w20（负数）。"""
        return -self.weights[20]

    @property
    def factor(self) -> float:
        """FACTOR = 0.9^(1/DECAY) - 1。标准参数下 = 0.9803464944。

        注意 `0.9` 是曲线标定值 `CURVE_RETENTION`，**不是** desired_retention。
        用 desired_retention 会让"改目标记忆率"同时扭曲记忆曲线，物理上说不通。
        """
        return CURVE_RETENTION ** (1.0 / self.decay) - 1.0


DEFAULT_PARAMS = Params()


# ---------------------------------------------------------------------------
# 基础量
# ---------------------------------------------------------------------------


def clamp(value: float, low: float, high: float) -> float:
    return low if value < low else high if value > high else value


def retrievability(elapsed_days: float, stability: float, params: Params = DEFAULT_PARAMS) -> float:
    """R(t,S) = (1 + FACTOR * t / S) ^ DECAY。t<=0 视为刚复习过，R=1。"""
    if stability <= 0:
        return 0.0
    if elapsed_days <= 0:
        return 1.0
    return (1.0 + params.factor * elapsed_days / stability) ** params.decay


def initial_stability(grade: int, params: Params = DEFAULT_PARAMS) -> float:
    """S0(G) = w[G-1]，下限 0.001。"""
    _check_grade(grade)
    return max(params.weights[grade - 1], MIN_STABILITY)


def initial_difficulty_raw(grade: int, params: Params = DEFAULT_PARAMS) -> float:
    """D0(G) = w4 - e^(w5*(G-1)) + 1，**未夹取**。

    注意：G=4 时约为 -4.77，落在 [1,10] 之外。这个未夹取的值在难度更新里必须用到
    （w7 那一项），所以单独暴露出来，不要用夹取后的版本。
    """
    _check_grade(grade)
    w = params.weights
    return w[4] - math.exp(w[5] * (grade - 1)) + 1.0


def initial_difficulty(grade: int, params: Params = DEFAULT_PARAMS) -> float:
    """夹取到 [1,10] 的初始难度，用于**首评写入**。"""
    return clamp(initial_difficulty_raw(grade, params), MIN_DIFFICULTY, MAX_DIFFICULTY)


def next_difficulty(difficulty: float, grade: int, params: Params = DEFAULT_PARAMS) -> float:
    """D' = w7*D0(4)_raw + (1-w7)*(D + damped)，再夹 [1,10]。

    damped = (10 - D) * ΔD / 9，ΔD = -w6*(G-3)。
    """
    _check_grade(grade)
    w = params.weights
    delta_d = -w[6] * (grade - 3)
    damped = (MAX_DIFFICULTY - difficulty) * delta_d / 9.0
    d_next = w[7] * initial_difficulty_raw(4, params) + (1.0 - w[7]) * (difficulty + damped)
    return clamp(d_next, MIN_DIFFICULTY, MAX_DIFFICULTY)


def next_stability(
    stability: float,
    difficulty: float,
    recall_prob: float,
    grade: int,
    params: Params = DEFAULT_PARAMS,
) -> float:
    """S' 的两条分支：成功（G∈{2,3,4}）与遗忘（G==1）。"""
    _check_grade(grade)
    w = params.weights

    if grade == 1:
        # 遗忘：S_forget vs S_short 取小
        s_forget = (
            w[11]
            * difficulty ** (-w[12])
            * ((stability + 1.0) ** w[13] - 1.0)
            * math.exp((1.0 - recall_prob) * w[14])
        )
        s_short = stability / math.exp(w[17] * w[18])
        s_next = min(s_forget, s_short)
    else:
        hard_penalty = w[15] if grade == 2 else 1.0
        easy_bonus = w[16] if grade == 4 else 1.0
        s_next = stability * (
            1.0
            + math.exp(w[8])
            * (11.0 - difficulty)
            * stability ** (-w[9])
            * (math.exp((1.0 - recall_prob) * w[10]) - 1.0)
            * hard_penalty
            * easy_bonus
        )

    return max(s_next, MIN_STABILITY)


def next_interval(
    stability: float,
    params: Params = DEFAULT_PARAMS,
    elapsed_days: float | None = None,
) -> int:
    """间隔天数。

    通式：I = round( S / FACTOR * (dr^(1/DECAY) - 1) )；
    由于 dr^(1/DECAY) - 1 就是 FACTOR，两者相消，标准参数下 I 恒等于 round(S)。
    这里写成通式是为了将来 desired_retention 变化时不用改代码。
    """
    if stability <= 0:
        return 1
    raw = stability / params.factor * (params.desired_retention ** (1.0 / params.decay) - 1.0)
    days = int(math.floor(raw + 0.5))
    if elapsed_days is not None and elapsed_days < 1 and days < 1:
        days = 1
    return int(clamp(days, 1, params.maximum_interval))


# ---------------------------------------------------------------------------
# 对外接口
# ---------------------------------------------------------------------------


@dataclass(frozen=True, slots=True)
class Interval:
    stability: float
    difficulty: float
    interval: int
    retrievability: float


@dataclass(frozen=True, slots=True)
class ComputeResult:
    stability: float
    difficulty: float
    interval: int
    retrievability: float
    curve_by_rating: dict[int, Interval]


def compute(
    *,
    stability: float | None,
    difficulty: float | None,
    elapsed_days: int | None,
    rating: int,
    params: Params = DEFAULT_PARAMS,
) -> ComputeResult:
    """单档计算。stability 为 None 表示首次学习。"""
    _check_grade(rating)

    if stability is None or stability <= 0:
        s = initial_stability(rating, params)
        d = initial_difficulty(rating, params)
        return ComputeResult(
            stability=s,
            difficulty=d,
            interval=next_interval(s, params),
            retrievability=1.0,
            curve_by_rating={rating: Interval(s, d, next_interval(s, params), 1.0)},
        )

    d = clamp(float(difficulty if difficulty is not None else initial_difficulty(3, params)),
              MIN_DIFFICULTY, MAX_DIFFICULTY)
    elapsed = max(0.0, float(elapsed_days or 0))
    r = retrievability(elapsed, stability, params)
    s_next = next_stability(stability, d, r, rating, params)
    d_next = next_difficulty(d, rating, params)
    ivl = next_interval(s_next, params, elapsed)

    return ComputeResult(
        stability=s_next,
        difficulty=d_next,
        interval=ivl,
        retrievability=r,
        curve_by_rating={rating: Interval(s_next, d_next, ivl, r)},
    )


def compute_curve(
    *,
    stability: float | None,
    difficulty: float | None,
    elapsed_days: int | None,
    ratings: Iterable[int] = VALID_GRADES,
    params: Params = DEFAULT_PARAMS,
) -> dict[int, Interval]:
    """一次算出四档结果（前端"如果我选 easy 会怎样"用）。"""
    out: dict[int, Interval] = {}
    for g in ratings:
        r = compute(
            stability=stability,
            difficulty=difficulty,
            elapsed_days=elapsed_days,
            rating=g,
            params=params,
        )
        out[g] = r.curve_by_rating[g]
    return out


def _check_grade(grade: int) -> None:
    if grade not in VALID_GRADES:
        raise FSRSInputError(f"rating 必须是 {VALID_GRADES} 之一，实际 {grade!r}")