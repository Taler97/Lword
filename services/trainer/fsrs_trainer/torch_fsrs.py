"""Differentiable FSRS-6 equations used only by the offline optimizer.

This mirrors services/train-service/app/fsrs.py (the runtime formula).  It is
deliberately not the default compute path: a future formula change must update
both sides and make test_torch_parity.py pass.
"""

from __future__ import annotations

import torch
from torch import Tensor

from .spec import (
    CURVE_RETENTION, DEFAULT_WEIGHTS, LOWER, MAX_DIFFICULTY, MIN_DIFFICULTY,
    MIN_STABILITY, UPPER,
)


def curve_factor(weights: Tensor) -> Tensor:
    """FACTOR for DECAY = -w20 (the scalar code computes it in Params)."""
    return torch.pow(torch.as_tensor(CURVE_RETENTION, dtype=weights.dtype, device=weights.device), 1.0 / (-weights[20])) - 1.0


def initial_stability(weights: Tensor, ratings: Tensor) -> Tensor:
    """S0(G) = max(w[G-1], .001). ratings are 1..4 and broadcastable."""
    return weights[ratings.long() - 1].clamp_min(MIN_STABILITY)


def initial_difficulty_raw(weights: Tensor, ratings: Tensor) -> Tensor:
    return weights[4] - torch.exp(weights[5] * (ratings.to(weights.dtype) - 1.0)) + 1.0


def initial_difficulty(weights: Tensor, ratings: Tensor) -> Tensor:
    return initial_difficulty_raw(weights, ratings).clamp(MIN_DIFFICULTY, MAX_DIFFICULTY)


def retrievability(elapsed_days: Tensor, stability: Tensor, weights: Tensor) -> Tensor:
    """R(t,S) = (1 + FACTOR*t/S)^DECAY; t<=0 means just-reviewed, R=1."""
    factor = curve_factor(weights)
    safe_s = stability.clamp_min(MIN_STABILITY)
    value = torch.pow(1.0 + factor * elapsed_days / safe_s, -weights[20])
    return torch.where(elapsed_days <= 0, torch.ones_like(value), value)


def next_difficulty(difficulty: Tensor, ratings: Tensor, weights: Tensor) -> Tensor:
    delta_d = -weights[6] * (ratings.to(weights.dtype) - 3.0)
    damped = (MAX_DIFFICULTY - difficulty) * delta_d / 9.0
    raw4 = weights[4] - torch.exp(weights[5] * 3.0) + 1.0
    result = weights[7] * raw4 + (1.0 - weights[7]) * (difficulty + damped)
    return result.clamp(MIN_DIFFICULTY, MAX_DIFFICULTY)


def next_stability(
    stability: Tensor, difficulty: Tensor, recall_prob: Tensor, ratings: Tensor, weights: Tensor,
) -> Tensor:
    """S' for both branches of docs/core/06 (not the py-fsrs short-term branch)."""
    float_rating = ratings.to(weights.dtype)
    s_forget = (
        weights[11]
        * torch.pow(difficulty, -weights[12])
        * (torch.pow(stability + 1.0, weights[13]) - 1.0)
        * torch.exp((1.0 - recall_prob) * weights[14])
    )
    s_short = stability / torch.exp(weights[17] * weights[18])
    hard_penalty = torch.where(ratings == 2, weights[15], torch.ones_like(float_rating))
    easy_bonus = torch.where(ratings == 4, weights[16], torch.ones_like(float_rating))
    s_success = stability * (
        1.0
        + torch.exp(weights[8])
        * (11.0 - difficulty)
        * torch.pow(stability, -weights[9])
        * (torch.exp((1.0 - recall_prob) * weights[10]) - 1.0)
        * hard_penalty
        * easy_bonus
    )
    result = torch.where(ratings == 1, torch.minimum(s_forget, s_short), s_success)
    return result.clamp_min(MIN_STABILITY)


def weights_tensor(device=None) -> Tensor:
    return torch.tensor(DEFAULT_WEIGHTS, dtype=torch.float64, device=device)


def bounds_tensors(weights: Tensor) -> tuple[Tensor, Tensor]:
    return (
        torch.tensor(LOWER, dtype=weights.dtype, device=weights.device),
        torch.tensor(UPPER, dtype=weights.dtype, device=weights.device),
    )
