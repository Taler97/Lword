"""下游服务客户端。

原则（docs/07-降级策略.md）：
  - compute 失败**不许抛**，一律返回降级结果；
  - user-service 拿不到设置就用默认值 —— 用户不该因为别人挂了就学不了。
"""

from __future__ import annotations

import asyncio
import logging
from dataclasses import dataclass

import httpx

from app.config import get_settings
from app.domain import mapping

log = logging.getLogger("srs.clients")


@dataclass(frozen=True, slots=True)
class ComputeOutcome:
    stability: float | None
    difficulty: float | None
    interval: int | None
    model_kind: str = "universal"
    degraded: bool = False
    reason: str | None = None


DEGRADED = ComputeOutcome(stability=None, difficulty=None, interval=None, degraded=True)

# SRS_FAKE_COMPUTE=true 时的固定间隔（单位天，按内部 grade 1..4）。
# 只服务联调演示：没有 train-service 也能把「学 → 复习 → 记录」跑完整。
FAKE_INTERVALS = {1: 1, 2: 3, 3: 7, 4: 15}


@dataclass(frozen=True, slots=True)
class UserSettings:
    daily_new_words: int
    hint_enabled: bool
    model_kind: str
    source: str = "default"


# ---------------------------------------------------------------------------
# train-service
# ---------------------------------------------------------------------------


async def compute_interval(
    *,
    user_id: int,
    word_id: int,
    rating: int,
    elapsed_days: int | None,
    stability: float | None,
    difficulty: float | None,
) -> ComputeOutcome:
    """调 FSRS compute。超时 300ms、重试 1 次，仍失败则降级（D-6）。"""
    s = get_settings()
    if s.fake_compute:
        # 联调开关：不碰网络，直接按评分查表；S/D 原样回传，方便前端看到"没推进"以外的假数据
        return ComputeOutcome(
            stability=stability,
            difficulty=difficulty,
            interval=FAKE_INTERVALS.get(rating, 1),
            model_kind="universal",
            degraded=False,
            reason="fake",
        )
    if not s.train_service_url:
        return ComputeOutcome(None, None, None, degraded=True, reason="train_service_url 未配置")

    body = {
        "user_id": user_id,
        "word_id": word_id,
        # 契约的 rating 是字符串四档；内部用 1..4 的 grade，出口这里翻译一次
        "rating": mapping.grade_to_rating(rating),
        "elapsed_days": elapsed_days,
        "stability": stability,
        "difficulty": difficulty,
    }
    url = s.train_service_url.rstrip("/") + "/train/fsrs/compute"
    timeout = s.train_timeout_ms / 1000.0
    attempts = max(0, s.train_retries) + 1

    async with httpx.AsyncClient(timeout=timeout) as client:
        for attempt in range(attempts):
            try:
                resp = await client.post(url, json=body)
            except (httpx.TimeoutException, httpx.TransportError) as exc:
                log.warning("compute 网络失败 attempt=%s user=%s word=%s err=%s",
                            attempt + 1, user_id, word_id, exc)
                if attempt + 1 < attempts:
                    await asyncio.sleep(0.03 * (attempt + 1))
                    continue
                return ComputeOutcome(None, None, None, degraded=True, reason="transport")

            if resp.status_code >= 500:
                log.warning("compute 5xx user=%s word=%s status=%s", user_id, word_id, resp.status_code)
                return ComputeOutcome(None, None, None, degraded=True, reason=f"http{resp.status_code}")

            if resp.status_code >= 400:
                log.warning("compute 4xx user=%s word=%s status=%s body=%s",
                            user_id, word_id, resp.status_code, resp.text[:200])
                return ComputeOutcome(None, None, None, degraded=True, reason=f"http{resp.status_code}")

            try:
                payload = resp.json()
            except ValueError:
                return ComputeOutcome(None, None, None, degraded=True, reason="bad_json")

            if payload.get("code") != 0:
                return ComputeOutcome(None, None, None, degraded=True,
                                      reason=f"code{payload.get('code')}")

            data = payload.get("data") or {}
            try:
                # 字段名按 docs/02 §5.1 的 FSRSInterval：next_interval_days / new_stability / new_difficulty
                return ComputeOutcome(
                    stability=float(data["new_stability"]),
                    difficulty=float(data["new_difficulty"]),
                    interval=int(data["next_interval_days"]),
                    model_kind=str(data.get("model_kind", "universal")),
                    degraded=False,
                )
            except (KeyError, TypeError, ValueError):
                return ComputeOutcome(None, None, None, degraded=True, reason="bad_payload")

    return ComputeOutcome(None, None, None, degraded=True, reason="exhausted")


# ---------------------------------------------------------------------------
# user-service
# ---------------------------------------------------------------------------


async def get_user_settings(user_id: int) -> UserSettings:
    """取用户设置；失败用默认值，不阻断学习。"""
    s = get_settings()
    fallback = UserSettings(
        daily_new_words=s.default_daily_new_words,
        hint_enabled=s.default_hint_enabled,
        model_kind=s.default_model_kind,
        source="default",
    )
    if not s.user_service_url:
        return fallback

    url = s.user_service_url.rstrip("/") + f"/users/internal/settings/{user_id}"
    try:
        async with httpx.AsyncClient(timeout=0.5) as client:
            resp = await client.get(url, headers={"X-Service": "srs"})
            if resp.status_code != 200:
                return fallback
            payload = resp.json()
            if payload.get("code") != 0:
                return fallback
            data = payload.get("data") or {}
            return UserSettings(
                daily_new_words=int(data.get("daily_new_words", fallback.daily_new_words)),
                hint_enabled=bool(data.get("hint_enabled", fallback.hint_enabled)),
                model_kind=str(data.get("fsrs_model_kind", fallback.model_kind)),
                source="user",
            )
    except (httpx.HTTPError, ValueError, TypeError) as exc:
        log.warning("读取用户设置失败 user=%s err=%s，使用默认值", user_id, exc)
        return fallback