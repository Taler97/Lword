from __future__ import annotations

import math

import pytest
import torch

from fsrs_trainer.data import build_dataset
from fsrs_trainer.spec import DEFAULT_WEIGHTS, LOWER, UPPER
from fsrs_trainer.synthetic import make_synthetic_export
from fsrs_trainer.torch_fsrs import weights_tensor
from fsrs_trainer.train import (
    InsufficientDataError, TrainConfig, chronological_split, pad_dataset,
    predict_probabilities, train_dataset,
)


def _rec(word, rating, ts, *, first=False, elapsed=None):
    return {
        "word_id": word, "rating": rating, "reviewed_at": ts,
        "state_before": None if first else "review",
        "elapsed_days": elapsed,
    }


def test_chronological_split_uses_last_events_by_time():
    dataset = build_dataset([
        _rec("wa", "good", "2025-01-01T00:00:00Z", first=True),
        _rec("wb", "good", "2025-01-01T00:00:00Z", first=True),
        _rec("wa", "good", "2025-01-02T00:00:00Z", elapsed=1),
        _rec("wb", "good", "2025-01-03T00:00:00Z", elapsed=2),
        _rec("wb", "good", "2025-01-04T00:00:00Z", elapsed=1),
        _rec("wa", "good", "2025-01-05T00:00:00Z", elapsed=3),
        _rec("wa", "good", "2025-01-10T00:00:00Z", elapsed=5),
    ])
    padded = pad_dataset(dataset)
    split = chronological_split(padded, 0.4)
    assert split.train_events == 3
    assert split.holdout_events == 2
    assert bool(split.holdout.any()) and bool(split.train.any())
    # The latest two events (Jan 5 and Jan 10) are in holdout.
    assert float(padded.event_times[split.holdout].min()) == 1736035200.0


def test_padded_probabilities_match_scalar_chain():
    from test_torch_parity import SCALAR as fsrs
    dataset = build_dataset([
        _rec("w1", "good", "2025-01-01T00:00:00Z", first=True),
        _rec("w1", "good", "2025-01-04T00:00:00Z", elapsed=3),
        _rec("w1", "again", "2025-01-14T00:00:00Z", elapsed=10),
    ])
    padded = pad_dataset(dataset)
    probabilities = predict_probabilities(padded, weights_tensor()).detach()
    first = fsrs.compute(stability=None, difficulty=None, elapsed_days=None, rating=3)
    second = fsrs.compute(stability=first.stability, difficulty=first.difficulty, elapsed_days=3, rating=3)
    third = fsrs.compute(stability=second.stability, difficulty=second.difficulty, elapsed_days=10, rating=1)
    assert float(probabilities[0, 0]) == pytest.approx(second.retrievability, rel=1e-13)
    assert float(probabilities[0, 1]) == pytest.approx(third.retrievability, rel=1e-13)
    assert float(padded.labels[0, 0]) == 1.0
    assert float(padded.labels[0, 1]) == 0.0


def test_short_sequences_are_rejected():
    dataset = build_dataset([_rec("w1", "good", "2025-01-01T00:00:00Z", first=True)])
    with pytest.raises(InsufficientDataError):
        pad_dataset(dataset)
    with pytest.raises(InsufficientDataError):
        train_dataset(dataset, TrainConfig(epochs=2, device="cpu"))
    with pytest.raises(ValueError):
        TrainConfig(holdout_fraction=0.0).validate()


def test_training_improves_holdout_on_synthetic_reviews():
    export = make_synthetic_export(seed=20261224, word_count=48, min_reviews=10, max_reviews=20)
    dataset = build_dataset(export["records"])
    assert dataset.skipped_records == 0
    result = train_dataset(
        dataset,
        TrainConfig(epochs=180, learning_rate=0.03, patience=45, device="cpu"),
        git_sha="test-sha",
    )
    assert len(result.weights) == 21
    assert all(low <= value <= high for value, low, high in zip(result.weights, LOWER, UPPER))
    assert result.weights[19] == DEFAULT_WEIGHTS[19]
    assert result.weights != DEFAULT_WEIGHTS
    assert result.train_events + result.holdout_events == dataset.loss_event_count
    assert result.holdout_rmse < result.baseline_rmse
    payload = result.model_payload("u_synthetic")
    assert set(payload) == {
        "user_id", "algorithm", "weights", "holdout_rmse", "baseline_rmse",
        "review_count", "word_count", "span_days", "data_until", "git_sha", "trained_at",
    }
    assert payload["algorithm"] == "FSRS-6"
    assert payload["git_sha"] == "test-sha"
    assert payload["review_count"] == dataset.review_count
    assert len(payload["weights"]) == 21
