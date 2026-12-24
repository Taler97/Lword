"""Optimize FSRS-6 weights on held-out future reviews."""

from __future__ import annotations

from dataclasses import dataclass
from datetime import datetime, timezone
import math
from typing import Callable

import torch
import torch.nn.functional as functional
from torch import Tensor

from .data import Dataset
from .spec import (
    DEFAULT_WEIGHTS, LOWER, PINNED_WEIGHT_INDEXES, UPPER, validate_weights,
)
from .torch_fsrs import (
    bounds_tensors,
    initial_difficulty, initial_stability, next_difficulty, next_stability,
    retrievability, weights_tensor,
)


class InsufficientDataError(ValueError):
    """There are not enough usable non-first reviews for a chronological split."""


@dataclass(frozen=True, slots=True)
class TrainConfig:
    holdout_fraction: float = 0.2
    epochs: int = 200
    learning_rate: float = 0.03
    min_learning_rate_factor: float = 0.05
    patience: int = 50
    seed: int = 0
    device: str = "auto"

    def validate(self) -> None:
        if not 0.0 < self.holdout_fraction < 1.0:
            raise ValueError("holdout_fraction must be between 0 and 1")
        if self.epochs < 1:
            raise ValueError("epochs must be >= 1")
        if not self.learning_rate > 0:
            raise ValueError("learning_rate must be > 0")
        if self.patience < 1:
            raise ValueError("patience must be >= 1")


@dataclass
class PaddedDataset:
    """Episodes padded to [batch, max_len] for vectorized recurrence."""

    ratings: Tensor  # long [B, T], position 0 is the first review
    elapsed: Tensor  # float64 [B, T-1]
    event_mask: Tensor  # bool [B, T-1]
    labels: Tensor  # float64 [B, T-1], 1 iff rating != again
    event_times: Tensor  # float64 [B, T-1], unix seconds

    @property
    def valid_event_count(self) -> int:
        return int(self.event_mask.sum().item())


@dataclass(frozen=True, slots=True)
class SplitMasks:
    train: Tensor
    holdout: Tensor
    train_events: int
    holdout_events: int
    boundary_time: float | None


@dataclass(frozen=True, slots=True)
class TrainResult:
    weights: tuple[float, ...]
    holdout_rmse: float
    baseline_rmse: float
    train_rmse: float
    train_events: int
    holdout_events: int
    epochs_run: int
    best_epoch: int
    best_train_loss: float
    device: str
    review_count: int
    word_count: int
    span_days: int
    data_until: str
    trained_at: str
    git_sha: str

    def model_payload(self, user_id: str | int) -> dict:
        return {
            "user_id": user_id,
            "algorithm": "FSRS-6",
            "weights": list(self.weights),
            "holdout_rmse": round(float(self.holdout_rmse), 6),
            "baseline_rmse": round(float(self.baseline_rmse), 6),
            "review_count": self.review_count,
            "word_count": self.word_count,
            "span_days": self.span_days,
            "data_until": self.data_until,
            "git_sha": self.git_sha,
            "trained_at": self.trained_at,
        }


def resolve_device(preference: str) -> torch.device:
    if preference == "auto":
        return torch.device("cuda" if torch.cuda.is_available() else "cpu")
    device = torch.device(preference)
    if device.type == "cuda" and not torch.cuda.is_available():
        raise RuntimeError("CUDA was requested but is not available")
    return device


def pad_dataset(dataset: Dataset, device: torch.device | str = "cpu") -> PaddedDataset:
    if not dataset.episodes:
        raise InsufficientDataError("dataset has no episodes")
    batch = len(dataset.episodes)
    length = max(len(episode.grades) for episode in dataset.episodes)
    if length < 2:
        raise InsufficientDataError("need at least one non-first review (a sequence of length >= 2)")
    target_device = torch.device(device)
    ratings = torch.ones((batch, length), dtype=torch.long, device=target_device)
    elapsed = torch.ones((batch, length - 1), dtype=torch.float64, device=target_device)
    mask = torch.zeros((batch, length - 1), dtype=torch.bool, device=target_device)
    times = torch.zeros((batch, length - 1), dtype=torch.float64, device=target_device)
    for row, episode in enumerate(dataset.episodes):
        n = len(episode.grades)
        ratings[row, :n] = torch.tensor(episode.grades, dtype=torch.long, device=target_device)
        if n > 1:
            elapsed[row, :n - 1] = torch.tensor(episode.elapsed_days, dtype=torch.float64, device=target_device)
            mask[row, :n - 1] = True
            times[row, :n - 1] = torch.tensor(
                [value.timestamp() for value in episode.reviewed_at[1:]],
                dtype=torch.float64, device=target_device,
            )
    labels = (ratings[:, 1:] >= 2).to(torch.float64)
    return PaddedDataset(ratings, elapsed, mask, labels, times)


def chronological_split(padded: PaddedDataset, holdout_fraction: float) -> SplitMasks:
    """"Last fraction of training events by timestamp" split (never shuffled)."""
    if not 0.0 < holdout_fraction < 1.0:
        raise ValueError("holdout_fraction must be between 0 and 1")
    rows = torch.nonzero(padded.event_mask, as_tuple=False).tolist()
    if not rows:
        raise InsufficientDataError("no supervised events after the first reviews")
    ordered = sorted(
        rows,
        key=lambda pair: (float(padded.event_times[pair[0], pair[1]].item()), pair[0], pair[1]),
    )
    total = len(ordered)
    holdout_count = max(1, int(math.floor(total * holdout_fraction + 0.5)))
    if holdout_count >= total:
        raise InsufficientDataError(
            f"chronological holdout leaves no training events ({total} total, {holdout_count} holdout)"
        )
    train_mask = torch.zeros_like(padded.event_mask)
    holdout_mask = torch.zeros_like(padded.event_mask)
    for row, step in ordered[:-holdout_count]:
        train_mask[row, step] = True
    for row, step in ordered[-holdout_count:]:
        holdout_mask[row, step] = True
    boundary = float(padded.event_times[ordered[-holdout_count][0], ordered[-holdout_count][1]].item())
    return SplitMasks(train_mask, holdout_mask, total - holdout_count, holdout_count, boundary)


def predict_probabilities(padded: PaddedDataset, weights: Tensor) -> Tensor:
    """Return predicted recall probability for each non-first event, [B, T-1].

    The recurrence uses the actual observed grade to update the hidden state,
    exactly like the runtime compute.  Only the prediction at that event is
    compared with the binary label (rating != again).
    """
    ratings = padded.ratings
    stability = initial_stability(weights, ratings[:, 0])
    difficulty = initial_difficulty(weights, ratings[:, 0])
    predictions = []
    for step in range(ratings.shape[1] - 1):
        valid = padded.event_mask[:, step]
        # Safe placeholder input for padding positions; masked after use.
        elapsed = torch.where(valid, padded.elapsed[:, step], torch.ones_like(padded.elapsed[:, step]))
        recall = retrievability(elapsed, stability, weights)
        grade = ratings[:, step + 1]
        next_d = next_difficulty(difficulty, grade, weights)
        next_s = next_stability(stability, difficulty, recall, grade, weights)
        stability = torch.where(valid, next_s, stability)
        difficulty = torch.where(valid, next_d, difficulty)
        predictions.append(recall)
    return torch.stack(predictions, dim=1)


def _weighted_bce(predictions: Tensor, labels: Tensor, mask: Tensor) -> Tensor:
    clipped = predictions[mask].clamp(1e-12, 1.0 - 1e-12)
    return functional.binary_cross_entropy(clipped, labels[mask])


def _rmse(predictions: Tensor, labels: Tensor, mask: Tensor) -> float:
    if not bool(mask.any()):
        return float("nan")
    diff = predictions[mask] - labels[mask]
    return float(torch.sqrt(torch.mean(diff * diff)).item())


def _project(weights: Tensor) -> None:
    with torch.no_grad():
        lower, upper = bounds_tensors(weights)
        weights.clamp_(lower, upper)
        for index in PINNED_WEIGHT_INDEXES:
            weights[index] = DEFAULT_WEIGHTS[index]


def _iso(value: datetime) -> str:
    return value.astimezone(timezone.utc).isoformat(timespec="milliseconds").replace("+00:00", "Z")


def train_dataset(
    dataset: Dataset,
    config: TrainConfig | None = None,
    *,
    git_sha: str = "",
    trained_at: datetime | None = None,
    progress: Callable[[int, float], None] | None = None,
) -> TrainResult:
    config = config or TrainConfig()
    config.validate()
    device = resolve_device(config.device)
    torch.manual_seed(config.seed)
    if device.type == "cuda":
        torch.cuda.manual_seed_all(config.seed)

    padded = pad_dataset(dataset, device)
    split = chronological_split(padded, config.holdout_fraction)
    if split.train_events < 1 or split.holdout_events < 1:
        raise InsufficientDataError("need both training and holdout events")

    weights = weights_tensor(device).requires_grad_(True)
    baseline_weights = weights_tensor(device)
    with torch.no_grad():
        baseline_predictions = predict_probabilities(padded, baseline_weights)
        baseline_rmse = _rmse(baseline_predictions, padded.labels, split.holdout)
        initial_loss = float(_weighted_bce(baseline_predictions, padded.labels, split.train).item())

    optimizer = torch.optim.Adam([weights], lr=config.learning_rate)
    scheduler = torch.optim.lr_scheduler.CosineAnnealingLR(
        optimizer,
        T_max=config.epochs,
        eta_min=config.learning_rate * config.min_learning_rate_factor,
    )
    best_state = weights.detach().clone()
    best_loss = initial_loss
    best_epoch = 0
    stale = 0
    epochs_run = 0
    for epoch in range(1, config.epochs + 1):
        epochs_run = epoch
        optimizer.zero_grad(set_to_none=True)
        predictions = predict_probabilities(padded, weights)
        loss = _weighted_bce(predictions, padded.labels, split.train)
        if not bool(torch.isfinite(loss)):
            raise RuntimeError(f"non-finite training loss at epoch {epoch}")
        loss.backward()
        if weights.grad is not None:
            for index in PINNED_WEIGHT_INDEXES:
                weights.grad[index] = 0.0
        optimizer.step()
        scheduler.step()
        _project(weights)
        with torch.no_grad():
            current_loss = float(_weighted_bce(predict_probabilities(padded, weights), padded.labels, split.train).item())
        if current_loss < best_loss - 1e-9:
            best_loss = current_loss
            best_state = weights.detach().clone()
            best_epoch = epoch
            stale = 0
        else:
            stale += 1
        if progress is not None and (epoch == 1 or epoch % 25 == 0 or epoch == config.epochs):
            progress(epoch, current_loss)
        if stale >= config.patience:
            break

    with torch.no_grad():
        candidate_predictions = predict_probabilities(padded, best_state)
        holdout_rmse = _rmse(candidate_predictions, padded.labels, split.holdout)
        train_rmse = _rmse(candidate_predictions, padded.labels, split.train)
    candidate_tuple = tuple(float(value) for value in best_state.detach().cpu().tolist())
    validate_weights(candidate_tuple)
    return TrainResult(
        weights=candidate_tuple,
        holdout_rmse=holdout_rmse,
        baseline_rmse=baseline_rmse,
        train_rmse=train_rmse,
        train_events=split.train_events,
        holdout_events=split.holdout_events,
        epochs_run=epochs_run,
        best_epoch=best_epoch,
        best_train_loss=best_loss,
        device=str(device),
        review_count=dataset.review_count,
        word_count=dataset.word_count,
        span_days=dataset.span_days,
        data_until=_iso(dataset.data_until),
        trained_at=_iso(trained_at or datetime.now(timezone.utc)),
        git_sha=git_sha,
    )
