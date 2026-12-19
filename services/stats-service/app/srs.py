"""HTTP adapters for v2 study attempts and state batch APIs."""

from __future__ import annotations

import re
from dataclasses import dataclass
from datetime import datetime, timezone
from typing import Any

import httpx

from app.errors import ApiError
from app.service_token import ServiceTokenProvider

_WORD_ID = re.compile(r"^w_[0-9]{8}$")
_OPERATION_ID = re.compile(
    r"^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$"
)
_STAGES = frozenset({"review", "first_recall", "learn", "quick_known"})
_STAGE_RATINGS = {
    "review": frozenset({"again", "hard", "good", "easy"}),
    "first_recall": frozenset({"again", "hard", "good", "easy"}),
    "learn": frozenset({None}),
    "quick_known": frozenset({None}),
}
_PAGE_SIZE = 1000
_STATES_CHUNK = 2000


def _bad_payload(detail: str) -> ApiError:
    return ApiError(502, 90003, f"srs-service 响应不符合契约：{detail}")


def _is_int(value: Any) -> bool:
    return type(value) is int


def _parse_timestamp(raw: Any) -> datetime:
    if not isinstance(raw, str) or not raw:
        raise ValueError("timestamp is not a string")
    if raw.endswith("Z") or raw.endswith("z"):
        raw = raw[:-1] + "+00:00"
    value = datetime.fromisoformat(raw)
    if value.tzinfo is None:
        raise ValueError("timestamp has no timezone")
    return value.astimezone(timezone.utc)


def _iso_utc_ms(value: datetime) -> str:
    value = value.astimezone(timezone.utc)
    return value.strftime("%Y-%m-%dT%H:%M:%S.") + f"{value.microsecond // 1000:03d}Z"


@dataclass(frozen=True, slots=True)
class StudyAttempt:
    word_id: str
    stage: str
    rating: str | None
    operation_id: str
    created_at: datetime


@dataclass(frozen=True, slots=True)
class StateItem:
    word_id: str
    mastery: str | None
    fsrs_state: str | None


def parse_study_attempt(raw: Any) -> StudyAttempt:
    """Validate one accepted action from the v2 study-attempts export."""
    if not isinstance(raw, dict):
        raise _bad_payload("attempts[] 不是对象")
    word_id = raw.get("word_id")
    if not isinstance(word_id, str) or not _WORD_ID.fullmatch(word_id):
        raise _bad_payload("word_id 非法")
    stage = raw.get("stage")
    if stage not in _STAGES:
        raise _bad_payload("stage 非法")
    if "rating" not in raw:
        raise _bad_payload("attempt 缺少 rating")
    rating = raw.get("rating")
    if rating not in _STAGE_RATINGS[stage]:
        raise _bad_payload("rating 与 stage 不匹配")
    operation_id = raw.get("operation_id")
    if not isinstance(operation_id, str) or not _OPERATION_ID.fullmatch(operation_id):
        raise _bad_payload("operation_id 非法")
    try:
        created_at = _parse_timestamp(raw.get("created_at"))
    except (ValueError, TypeError):
        raise _bad_payload("created_at 非法") from None
    return StudyAttempt(
        word_id=word_id,
        stage=stage,
        rating=rating,
        operation_id=operation_id.lower(),
        created_at=created_at,
    )


def parse_state_item(raw: Any) -> StateItem:
    if not isinstance(raw, dict):
        raise _bad_payload("states[] 不是对象")
    word_id = raw.get("word_id")
    if not isinstance(word_id, str) or not _WORD_ID.fullmatch(word_id):
        raise _bad_payload("states[].word_id 非法")
    mastery = raw.get("mastery")
    if mastery is not None and not isinstance(mastery, str):
        raise _bad_payload("states[].mastery 非法")
    fsrs_state = raw.get("fsrs_state")
    if fsrs_state is not None and not isinstance(fsrs_state, str):
        raise _bad_payload("states[].fsrs_state 非法")
    if "mastery" not in raw or "fsrs_state" not in raw:
        raise _bad_payload("states[] 缺少 mastery 或 fsrs_state")
    return StateItem(word_id=word_id, mastery=mastery, fsrs_state=fsrs_state)


class SrsClient:
    """SRS-only client. Never talks to any database directly."""

    def __init__(self, service_url: str, tokens: ServiceTokenProvider, http_client: httpx.AsyncClient):
        self._base = service_url.rstrip("/")
        self._tokens = tokens
        self._http = http_client

    async def _request(
        self,
        method: str,
        path: str,
        *,
        params: dict[str, Any] | None = None,
        json_body: dict[str, Any] | None = None,
    ) -> Any:
        for attempt in (0, 1):
            token = await self._tokens.get()
            try:
                response = await self._http.request(
                    method,
                    self._base + path,
                    params=params,
                    json=json_body,
                    headers={"Authorization": f"Bearer {token}"},
                )
            except httpx.HTTPError as exc:
                raise ApiError(502, 90003, "srs-service 暂不可用") from exc
            if response.status_code == 401 and attempt == 0:
                self._tokens.invalidate(token)
                continue
            if response.status_code != 200:
                raise ApiError(502, 90003, f"srs-service 返回 HTTP {response.status_code}")
            try:
                body = response.json()
                if not isinstance(body, dict) or type(body.get("code")) is not int or body.get("code") != 0:
                    raise ValueError("not a success envelope")
                if "data" not in body:
                    raise ValueError("missing data")
                return body["data"]
            except (ValueError, TypeError) as exc:
                raise ApiError(502, 90003, "srs-service 响应不是有效成功信封") from exc
        raise ApiError(502, 90003, "srs-service service token 被拒绝")

    async def export_study_attempts(self, user_id: int, until: datetime) -> list[StudyAttempt]:
        """Read all v2 accepted actions at one fixed until, with stable pagination."""
        attempts: list[StudyAttempt] = []
        seen_operations: dict[str, StudyAttempt] = {}
        expected_total: int | None = None
        page = 1
        previous_created_at: datetime | None = None
        while expected_total is None or len(attempts) < expected_total:
            data = await self._request(
                "GET",
                "/srs/internal/study-attempts/export",
                params={
                    "user_id": str(user_id),
                    "since": "1970-01-01T00:00:00.000Z",
                    "until": _iso_utc_ms(until),
                    "page": str(page),
                    "page_size": str(_PAGE_SIZE),
                },
            )
            if not isinstance(data, dict):
                raise _bad_payload("export data 不是对象")
            page_value = data.get("page")
            page_size_value = data.get("page_size")
            total = data.get("total")
            raw_attempts = data.get("attempts")
            if not _is_int(page_value) or page_value != page:
                raise _bad_payload("export page 与请求不一致")
            if not _is_int(page_size_value) or page_size_value != _PAGE_SIZE:
                raise _bad_payload("export page_size 与请求不一致")
            if not _is_int(total) or total < 0:
                raise _bad_payload("export total 非法")
            if not isinstance(raw_attempts, list):
                raise _bad_payload("export attempts 不是数组")
            if expected_total is None:
                expected_total = total
            elif expected_total != total:
                raise _bad_payload("分页 total 发生变化")
            if len(raw_attempts) > _PAGE_SIZE:
                raise _bad_payload("分页记录数超过 page_size")
            before_count = len(attempts)
            parsed = [parse_study_attempt(item) for item in raw_attempts]
            for attempt in parsed:
                if attempt.created_at > until:
                    raise _bad_payload("created_at 超过固定 until")
                # The contract orders by (created_at ASC, id ASC). The bigint id is
                # not exported, so the observable timestamp order is nondecreasing.
                if previous_created_at is not None and attempt.created_at < previous_created_at:
                    raise _bad_payload("export 顺序不是 created_at 升序")
                previous_created_at = attempt.created_at
                # Offset pagination can repeat nearest rows at a page boundary.
                # operation_id is the accepted-action idempotency identity.
                previous = seen_operations.get(attempt.operation_id)
                if previous is not None:
                    if previous != attempt:
                        raise _bad_payload("同一 operation_id 的导出内容不一致")
                    continue
                seen_operations[attempt.operation_id] = attempt
                attempts.append(attempt)
            if len(attempts) > expected_total:
                raise _bad_payload("去重后的导出记录数超过 total")
            if len(raw_attempts) == 0 and len(attempts) < expected_total:
                raise _bad_payload("分页提前为空")
            if len(attempts) == before_count and len(attempts) < expected_total:
                raise _bad_payload("分页没有新记录，重试也无法收齐 total")
            page += 1
            if page > 1_000_000:
                raise _bad_payload("分页数异常")
        if expected_total is not None and len(attempts) != expected_total:
            raise _bad_payload("去重后的导出记录数不等于 total")
        return attempts

    async def get_states(self, user_id: int, word_ids: list[str]) -> list[StateItem]:
        """Fetch currently stored states; words without an FSRS state are simply absent."""
        result: list[StateItem] = []
        if not word_ids:
            return result
        unique = sorted(set(word_ids))
        for offset in range(0, len(unique), _STATES_CHUNK):
            chunk = unique[offset : offset + _STATES_CHUNK]
            data = await self._request(
                "POST",
                "/srs/internal/states/batch",
                json_body={"user_id": user_id, "word_ids": chunk},
            )
            if not isinstance(data, dict) or not isinstance(data.get("states"), list):
                raise _bad_payload("states/batch data.states 不是数组")
            found: dict[str, StateItem] = {}
            chunk_set = set(chunk)
            for raw in data["states"]:
                item = parse_state_item(raw)
                if item.word_id not in chunk_set:
                    raise _bad_payload("states/batch 返回了请求之外的 word_id")
                if item.word_id in found:
                    raise _bad_payload("states/batch 返回重复 word_id")
                found[item.word_id] = item
            # Attempt history can contain a pending first_recall (no user_words yet)
            # or a word later marked 秒了 (its FSRS state is cleared). The internal
            # endpoint only returns words that currently have an FSRS state, so an
            # omitted requested word is valid; it contributes no mastery bucket.
            result.extend(found[word_id] for word_id in chunk if word_id in found)
        return result
