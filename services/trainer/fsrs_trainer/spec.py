"""FSRS-6 constants shared by the scalar compute and differentiable trainer.

The values mirror ``services/train-service/app/fsrs.py``.  The trainer has a
differentiable torch copy of the equations; tests/test_torch_parity.py imports
the compute module by path and asserts both implementations agree.
"""

DEFAULT_WEIGHTS: tuple[float, ...] = (
    0.212, 1.2931, 2.3065, 8.2956, 6.4133, 0.8334, 3.0194, 0.001,
    1.8722, 0.1666, 0.796, 1.4835, 0.0614, 0.2629, 1.6483, 0.6014,
    1.8729, 0.5425, 0.0912, 0.0658, 0.1542,
)
LOWER: tuple[float, ...] = (
    0.001, 0.001, 0.001, 0.001, 1.0, 0.001, 0.001, 0.001, 0.0, 0.0, 0.001,
    0.001, 0.001, 0.001, 0.0, 0.0, 1.0, 0.0, 0.0, 0.0, 0.1,
)
UPPER: tuple[float, ...] = (
    100.0, 100.0, 100.0, 100.0, 10.0, 4.0, 4.0, 0.75, 4.5, 0.8, 3.5,
    5.0, 0.25, 0.9, 4.0, 1.0, 6.0, 2.0, 2.0, 0.8, 0.8,
)
MIN_STABILITY = 0.001
MIN_DIFFICULTY = 1.0
MAX_DIFFICULTY = 10.0
CURVE_RETENTION = 0.9
VALID_GRADES = (1, 2, 3, 4)

#: Schema rating -> FSRS grade (docs/core/06 §评分映射).
RATING_TO_GRADE = {"again": 1, "hard": 2, "good": 3, "easy": 4}

#: Current compute does not read w19 (see docs/core/06 / app/fsrs.py).  Training
#: pins it to its default rather than letting an unused coordinate drift.
PINNED_WEIGHT_INDEXES = (19,)


def validate_weights(weights: tuple[float, ...] | list[float]) -> None:
    """Reject anything train-service import would reject."""
    if len(weights) != 21:
        raise ValueError(f"weights must contain 21 values, got {len(weights)}")
    for i, (value, low, high) in enumerate(zip(weights, LOWER, UPPER)):
        if not (isinstance(value, (int, float)) and not isinstance(value, bool) and low <= float(value) <= high):
            raise ValueError(f"weight[{i}]={value!r} is outside [{low}, {high}]")
