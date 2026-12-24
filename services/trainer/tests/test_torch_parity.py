"""Parity between torch training equations and the scalar compute implementation."""

from __future__ import annotations

import importlib.util
import math
from pathlib import Path
import random
import sys

import pytest
import torch

from fsrs_trainer import spec
from fsrs_trainer import torch_fsrs as tf


def _load_scalar():
    path = Path(__file__).resolve().parents[2] / "train-service" / "app" / "fsrs.py"
    module_spec = importlib.util.spec_from_file_location("train_service_fsrs_for_test", path)
    assert module_spec is not None and module_spec.loader is not None
    module = importlib.util.module_from_spec(module_spec)
    # dataclasses looks the class's module up in sys.modules while processing.
    sys.modules[module_spec.name] = module
    module_spec.loader.exec_module(module)
    return module


SCALAR = _load_scalar()


def test_constants_match_train_service():
    assert spec.DEFAULT_WEIGHTS == SCALAR.FSRS6_DEFAULT_WEIGHTS
    assert spec.LOWER == SCALAR.LOWER
    assert spec.UPPER == SCALAR.UPPER
    assert spec.MIN_STABILITY == SCALAR.MIN_STABILITY
    assert (spec.MIN_DIFFICULTY, spec.MAX_DIFFICULTY) == (SCALAR.MIN_DIFFICULTY, SCALAR.MAX_DIFFICULTY)
    assert spec.CURVE_RETENTION == SCALAR.CURVE_RETENTION
    assert float(tf.curve_factor(tf.weights_tensor())) == pytest.approx(SCALAR.DEFAULT_PARAMS.factor, rel=1e-14)


@pytest.mark.parametrize("grade", [1, 2, 3, 4])
def test_initial_state_matches_scalar(grade):
    scalar = SCALAR.compute(stability=None, difficulty=None, elapsed_days=None, rating=grade)
    weights = tf.weights_tensor()
    rating = torch.tensor(grade)
    assert float(tf.initial_stability(weights, rating)) == pytest.approx(scalar.stability, rel=1e-13)
    assert float(tf.initial_difficulty(weights, rating)) == pytest.approx(scalar.difficulty, rel=1e-13)
    assert scalar.retrievability == 1.0


@pytest.mark.parametrize("grade", [1, 2, 3, 4])
def test_step_matches_scalar(grade):
    s0, d0, t = 2.3065, 2.1178, 1.0
    scalar = SCALAR.compute(stability=s0, difficulty=d0, elapsed_days=int(t), rating=grade)
    weights = tf.weights_tensor()
    s = torch.tensor(s0, dtype=torch.float64)
    d = torch.tensor(d0, dtype=torch.float64)
    r = tf.retrievability(torch.tensor(t, dtype=torch.float64), s, weights)
    s_next = tf.next_stability(s, d, r, torch.tensor(grade), weights)
    d_next = tf.next_difficulty(d, torch.tensor(grade), weights)
    assert float(r) == pytest.approx(scalar.retrievability, rel=1e-13)
    assert float(s_next) == pytest.approx(scalar.stability, rel=1e-13)
    assert float(d_next) == pytest.approx(scalar.difficulty, rel=1e-13)


def test_random_state_steps_match_scalar():
    rng = random.Random(7123)
    weights = tf.weights_tensor()
    for _ in range(120):
        s0 = math.exp(rng.uniform(math.log(0.05), math.log(200.0)))
        d0 = rng.uniform(1.0, 10.0)
        t = rng.randint(1, 365)
        grade = rng.choice([1, 2, 3, 4])
        scalar = SCALAR.compute(stability=s0, difficulty=d0, elapsed_days=t, rating=grade)
        s = torch.tensor(s0, dtype=torch.float64)
        d = torch.tensor(d0, dtype=torch.float64)
        r = tf.retrievability(torch.tensor(float(t), dtype=torch.float64), s, weights)
        s_next = tf.next_stability(s, d, r, torch.tensor(grade), weights)
        d_next = tf.next_difficulty(d, torch.tensor(grade), weights)
        assert float(r) == pytest.approx(scalar.retrievability, rel=1e-12, abs=1e-15)
        assert float(s_next) == pytest.approx(scalar.stability, rel=1e-12, abs=1e-15)
        assert float(d_next) == pytest.approx(scalar.difficulty, rel=1e-12, abs=1e-15)


def test_retrievability_nonpositive_elapsed_is_one():
    weights = tf.weights_tensor()
    s = torch.tensor(3.0, dtype=torch.float64)
    r = tf.retrievability(torch.tensor([-2.0, 0.0], dtype=torch.float64), s, weights)
    torch.testing.assert_close(r, torch.ones(2, dtype=torch.float64))


def test_validate_weights_rejects_out_of_bounds():
    spec.validate_weights(list(spec.DEFAULT_WEIGHTS))
    bad = list(spec.DEFAULT_WEIGHTS)
    bad[20] = 1.0
    with pytest.raises(ValueError):
        spec.validate_weights(bad)
    with pytest.raises(ValueError):
        spec.validate_weights(bad[:20])
