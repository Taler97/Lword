"""Turn exported review records into per-word FSRS trajectories."""

from __future__ import annotations

from collections import defaultdict
from dataclasses import dataclass
from datetime import datetime, timezone
import json
from pathlib import Path
from typing import Any, Mapping, Sequence

from .spec import RATING_TO_GRADE, VALID_GRADES


class DataError(ValueError):
    """Input is not a usable review export."""


@dataclass(frozen=True, slots=True)
class Episode:
    """Reviews of one word from a first review until the sequence is interrupted."""

    word_id: str
    grades: tuple[int, ...]
    elapsed_days: tuple[int, ...]
    reviewed_at: tuple[datetime, ...]

    @property
    def loss_events(self) -> int:
        return max(0, len(self.grades) - 1)


@dataclass(frozen=True, slots=True)
class Dataset:
    episodes: tuple[Episode, ...]
    review_count: int
    word_count: int
    span_days: int
    data_until: datetime
    skipped_records: int = 0
    min_reviewed_at: datetime | None = None

    @property
    def loss_event_count(self) -> int:
        return sum(episode.loss_events for episode in self.episodes)


def parse_reviewed_at(value: Any) -> datetime:
    if not isinstance(value, str) or not value:
        raise DataError("reviewed_at must be an RFC3339 string")
    try:
        parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
    except ValueError as exc:
        raise DataError(f"invalid reviewed_at {value!r}") from exc
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone.utc)
    return parsed.astimezone(timezone.utc)


def _parse_record(raw: Any, index: int) -> dict:
    if not isinstance(raw, Mapping):
        raise DataError(f"record {index} must be an object")
    word_id = raw.get("word_id")
    if not isinstance(word_id, str) or not word_id:
        raise DataError(f"record {index}: word_id must be a non-empty string")
    rating = raw.get("rating")
    if rating not in RATING_TO_GRADE:
        raise DataError(f"record {index}: unknown rating {rating!r}")
    grade = RATING_TO_GRADE[rating]
    if grade not in VALID_GRADES:  # defence in depth
        raise DataError(f"record {index}: invalid grade {grade}")
    reviewed_at = parse_reviewed_at(raw.get("reviewed_at"))
    return {
        "index": index,
        "word_id": word_id,
        "grade": grade,
        "reviewed_at": reviewed_at,
        "is_first": raw.get("state_before") is None,
        "elapsed_days": raw.get("elapsed_days"),
    }


def build_dataset(records: Sequence[Mapping[str, Any]]) -> Dataset:
    """Group records by word and build chains that start at state_before=null.

    A record in the middle of a history (for example because the export used a
    narrow ``since`` window) cannot be simulated from FSRS weights.  Such records
    and every later record in that broken chain are skipped until the next first
    review.  Missing/zero elapsed_days also break a chain rather than silently
    training on a garbled trajectory.
    """
    if not isinstance(records, Sequence) or isinstance(records, (str, bytes)):
        raise DataError("records must be a JSON array")
    grouped: dict[str, list[dict]] = defaultdict(list)
    for index, raw in enumerate(records):
        parsed = _parse_record(raw, index)
        grouped[parsed["word_id"]].append(parsed)

    episodes: list[Episode] = []
    skipped = 0
    included_times: list[datetime] = []
    for word_id in sorted(grouped):
        events = sorted(grouped[word_id], key=lambda item: (item["reviewed_at"], item["index"]))
        current: dict | None = None

        def finish() -> None:
            nonlocal current
            if current is None:
                return
            episodes.append(Episode(
                word_id=word_id,
                grades=tuple(current["grades"]),
                elapsed_days=tuple(current["elapsed_days"]),
                reviewed_at=tuple(current["reviewed_at"]),
            ))
            included_times.extend(current["reviewed_at"])
            current = None

        for event in events:
            if event["is_first"]:
                finish()
                current = {
                    "grades": [event["grade"]],
                    "elapsed_days": [],
                    "reviewed_at": [event["reviewed_at"]],
                }
                continue
            if current is None:
                skipped += 1
                continue
            elapsed = event["elapsed_days"]
            if isinstance(elapsed, bool) or not isinstance(elapsed, (int, float)) or elapsed < 1:
                # The chain's earlier reviews were only used to reach this event;
                # once it is invalid none of them form a usable complete sequence.
                skipped += len(current["grades"]) + 1
                current = None
                continue
            current["grades"].append(event["grade"])
            current["elapsed_days"].append(int(elapsed))
            current["reviewed_at"].append(event["reviewed_at"])
        finish()

    episodes.sort(key=lambda ep: (ep.reviewed_at[0], ep.word_id))
    if not episodes or not included_times:
        raise DataError("no complete review sequence starts with state_before=null")
    earliest = min(included_times)
    latest = max(included_times)
    return Dataset(
        episodes=tuple(episodes),
        review_count=sum(len(ep.grades) for ep in episodes),
        word_count=len({episode.word_id for episode in episodes}),
        span_days=max(0, int((latest - earliest).total_seconds() // 86400)),
        data_until=latest,
        skipped_records=skipped,
        min_reviewed_at=earliest,
    )


def extract_records(payload: Any) -> list[Mapping[str, Any]]:
    """Accept a bare record list, an export page, or our downloaded wrapper."""
    current = payload
    for _ in range(4):
        if isinstance(current, list):
            return current
        if not isinstance(current, Mapping):
            break
        if "records" in current:
            current = current["records"]
            continue
        if "data" in current:
            current = current["data"]
            continue
        break
    raise DataError("JSON must be a records array or contain data.records/records")


def load_export(path: str | Path) -> list[Mapping[str, Any]]:
    try:
        with Path(path).open("r", encoding="utf-8") as handle:
            payload = json.load(handle)
    except (OSError, json.JSONDecodeError) as exc:
        raise DataError(f"cannot read export {path}: {exc}") from exc
    return extract_records(payload)


def summarize_dataset(dataset: Dataset) -> dict[str, int | str | None]:
    return {
        "review_count": dataset.review_count,
        "word_count": dataset.word_count,
        "span_days": dataset.span_days,
        "loss_events": dataset.loss_event_count,
        "skipped_records": dataset.skipped_records,
        "data_until": dataset.data_until.isoformat().replace("+00:00", "Z"),
    }
