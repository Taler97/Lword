"""HTTP adapter for the existing SRS internal review export and state batch APIs."""

from __future__ import annotations

import re
from dataclasses import dataclass
from datetime import datetime, timezone
from typing import Any

import httpx

from app.errors import ApiError
from app.service_token import ServiceTokenProvider

_WORD_ID = re.compile(r"^w_[0-9]{8}$")
_RATINGS = frozenset({"again", "hard", "good", "easy"})
_HINTS = frozenset({"none", "l1", "l2", "l3"})
_FSRS_STATES = frozenset({"learning", "review", "relearning"})
_PAGE_SIZE = 1000
_STATES_CHUNK = 2000


def _bad_payload(detail: str) -> ApiError:
    return ApiError(502, 90003, f"srs-service 响应不符合契约：{detail}")


def _is_int(value: Any) -> bool:
    return type(value) is int


def _is_finite_number(value: Any) -> bool:
    return type(value) in (int, float) and value == value and value not in (float("inf"), float("-inf"))


def _optional(value: Any, predicate) -> bool:
    return value is None or predicate(value)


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
class ReviewRecord:
    word_id: str
    rating: str
    hint_level: str
    reviewed_at: datetime
    state_before: str | None
    state_after: str
    interval_before: int | None
    interval_after: int | None
    stability_before: float | None
    stability_after: float | None
    difficulty_before: float | None
    difficulty_after: float | None
    elapsed_days: int | None
    scheduled_days: int | None
    model_kind: str
    fsrs_version: int | None


@dataclass(frozen=True, slots=True)
class StateItem:
    word_id: str
    mastery: str | None
    fsrs_state: str | None


@dataclass(frozen=True, slots=True)
class ExportPage:
    records: list[ReviewRecord]
    page: int
    page_size: int
    total: int


def parse_review_record(raw: Any) -> ReviewRecord:
    """Validate the SRS export whitelist and retain every field for contract checks."""
    if not isinstance(raw, dict):
        raise _bad_payload("records[] 不是对象")
    word_id = raw.get("word_id")
    if not isinstance(word_id, str) or not _WORD_ID.fullmatch(word_id):
        raise _bad_payload("word_id 非法")
    rating = raw.get("rating")
    if rating not in _RATINGS:
        raise _bad_payload("rating 非法")
    hint_level = raw.get("hint_level")
    if hint_level not in _HINTS:
        raise _bad_payload("hint_level 非法")
    try:
        reviewed_at = _parse_timestamp(raw.get("reviewed_at"))
    except (ValueError, TypeError):
        raise _bad_payload("reviewed_at 非法") from None
    state_before = raw.get("state_before")
    if state_before is not None and state_before not in _FSRS_STATES:
        raise _bad_payload("state_before 非法")
    state_after = raw.get("state_after")
    if state_after not in _FSRS_STATES:
        raise _bad_payload("state_after 非法")
    if not _optional(raw.get("interval_before"), lambda v: _is_int(v) and v >= 0):
        raise _bad_payload("interval_before 非法")
    if not _optional(raw.get("interval_after"), lambda v: _is_int(v) and v >= 0):
        raise _bad_payload("interval_after 非法")
    for name in ("stability_before", "stability_after", "difficulty_before", "difficulty_after"):
        if not _optional(raw.get(name), _is_finite_number):
            raise _bad_payload(f"{name} 非法")
    for name in ("elapsed_days", "scheduled_days"):
        if not _optional(raw.get(name), lambda v: _is_int(v) and v >= 0):
            raise _bad_payload(f"{name} 非法")
    model_kind = raw.get("model_kind")
    if not isinstance(model_kind, str) or not model_kind:
        raise _bad_payload("model_kind 非法")
    fsrs_version = raw.get("fsrs_version")
    if fsrs_version is not None and not _is_int(fsrs_version):
        raise _bad_payload("fsrs_version 非法")
    return ReviewRecord(
        word_id=word_id,
        rating=rating,
        hint_level=hint_level,
        reviewed_at=reviewed_at,
        state_before=state_before,
        state_after=state_after,
        interval_before=raw.get("interval_before"),
        interval_after=raw.get("interval_after"),
        stability_before=raw.get("stability_before"),
        stability_after=raw.get("stability_after"),
        difficulty_before=raw.get("difficulty_before"),
        difficulty_after=raw.get("difficulty_after"),
        elapsed_days=raw.get("elapsed_days"),
        scheduled_days=raw.get("scheduled_days"),
        model_kind=model_kind,
        fsrs_version=fsrs_version,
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

    async def export_reviews(self, user_id: int, until: datetime) -> list[ReviewRecord]:
        """Read all pages at one fixed until, rejecting inconsistent pagination."""
        records: list[ReviewRecord] = []
        seen_records: set[ReviewRecord] = set()
        expected_total: int | None = None
        page = 1
        previous_reviewed_at: datetime | None = None
        while expected_total is None or len(records) < expected_total:
            data = await self._request(
                "GET",
                "/srs/internal/reviews/export",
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
            raw_records = data.get("records")
            if not _is_int(page_value) or page_value != page:
                raise _bad_payload("export page 与请求不一致")
            if not _is_int(page_size_value) or page_size_value != _PAGE_SIZE:
                raise _bad_payload("export page_size 与请求不一致")
            if not _is_int(total) or total < 0:
                raise _bad_payload("export total 非法")
            if not isinstance(raw_records, list):
                raise _bad_payload("export records 不是数组")
            if expected_total is None:
                expected_total = total
            elif expected_total != total:
                raise _bad_payload("分页 total 发生变化")
            if len(raw_records) > _PAGE_SIZE:
                raise _bad_payload("分页记录数超过 page_size")
            before_count = len(records)
            parsed = [parse_review_record(item) for item in raw_records]
            for record in parsed:
                if record.reviewed_at > until:
                    raise _bad_payload("reviewed_at 超过固定 until")
                # The contract's stable sort is (reviewed_at ASC, id ASC); id is not
                # exported, so only the observable timestamp order is checked.
                if previous_reviewed_at is not None and record.reviewed_at < previous_reviewed_at:
                    raise _bad_payload("export 顺序不是 reviewed_at 升序")
                previous_reviewed_at = record.reviewed_at
                # Offset pagination can repeat a record at a page boundary. The
                # export has no id, so equality of every exported field is the only
                # available identity. Never add one repeated record twice.
                if record in seen_records:
                    continue
                seen_records.add(record)
                records.append(record)
            if len(records) > expected_total:
                raise _bad_payload("去重后的导出记录数超过 total")
            if len(raw_records) == 0 and len(records) < expected_total:
                raise _bad_payload("分页提前为空")
            if len(records) == before_count and len(records) < expected_total:
                raise _bad_payload("分页没有新记录，重试也无法收齐 total")
            page += 1
            if page > 1_000_000:
                raise _bad_payload("分页数异常")
        if expected_total is not None and len(records) != expected_total:
            raise _bad_payload("去重后的导出记录数不等于 total")
        return records

    async def get_states(self, user_id: int, word_ids: list[str]) -> list[StateItem]:
        """Fetch current states for every exported word; a missing state is a 502."""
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
            missing = [word_id for word_id in chunk if word_id not in found]
            if missing:
                raise _bad_payload(f"states/batch 缺少 {len(missing)} 个已学词的状态")
            result.extend(found[word_id] for word_id in chunk)
        return result
