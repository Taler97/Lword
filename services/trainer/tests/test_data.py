from __future__ import annotations

import json
import pytest

from fsrs_trainer.data import DataError, build_dataset, extract_records, load_export


def rec(word, rating, ts, *, first=False, elapsed=None):
    return {
        "word_id": word,
        "rating": rating,
        "reviewed_at": ts,
        "state_before": None if first else "review",
        "elapsed_days": elapsed,
    }


def test_build_episodes_sorts_and_groups():
    records = [
        rec("w2", "good", "2025-01-07T00:00:00Z", elapsed=1),
        rec("w1", "good", "2025-01-04T00:00:00Z", elapsed=3),
        rec("w2", "hard", "2025-01-04T00:00:00Z", elapsed=1),
        rec("w1", "good", "2025-01-02T00:00:00Z", elapsed=2),
        rec("w1", "good", "2025-01-01T00:00:00Z", first=True),
        rec("w2", "again", "2025-01-01T00:00:00Z", first=True),
    ]
    dataset = build_dataset(records)
    assert dataset.review_count == 6
    assert dataset.word_count == 2
    assert dataset.loss_event_count == 4
    assert dataset.span_days == 6
    by_word = {episode.word_id: episode for episode in dataset.episodes}
    assert by_word["w1"].grades == (3, 3, 3)
    assert by_word["w1"].elapsed_days == (2, 3)
    assert by_word["w2"].grades == (1, 2, 3)
    assert by_word["w2"].elapsed_days == (1, 1)
    assert by_word["w1"].reviewed_at[0].isoformat() == "2025-01-01T00:00:00+00:00"


def test_mid_history_records_are_skipped_until_next_first():
    records = [
        rec("w1", "good", "2025-01-01T00:00:00Z", elapsed=3),  # no visible first
        rec("w1", "good", "2025-01-02T00:00:00Z", first=True),
        rec("w1", "good", "2025-01-03T00:00:00Z", elapsed=0),   # breaks chain
        rec("w1", "good", "2025-01-04T00:00:00Z", elapsed=1),   # mid broken chain
        rec("w1", "good", "2025-01-05T00:00:00Z", first=True),
        rec("w1", "hard", "2025-01-07T00:00:00Z", elapsed=2),
    ]
    dataset = build_dataset(records)
    assert dataset.review_count == 2
    assert dataset.loss_event_count == 1
    assert dataset.skipped_records == 4
    assert len(dataset.episodes) == 1
    assert dataset.episodes[0].grades == (3, 2)


def test_first_review_only_is_a_valid_sequence_with_no_loss_event():
    dataset = build_dataset([rec("w1", "easy", "2025-01-01T00:00:00Z", first=True)])
    assert dataset.review_count == 1
    assert dataset.loss_event_count == 0


def test_rejects_bad_rating_and_timestamp():
    with pytest.raises(DataError, match="unknown rating"):
        build_dataset([rec("w1", "perfect", "2025-01-01T00:00:00Z", first=True)])
    with pytest.raises(DataError, match="reviewed_at"):
        build_dataset([rec("w1", "good", "not-a-time", first=True)])


def test_extract_records_accepts_export_shapes(tmp_path):
    records = [{"word_id": "w1"}]
    assert extract_records(records) == records
    assert extract_records({"records": records}) == records
    assert extract_records({"data": {"records": records, "total": 1}}) == records
    path = tmp_path / "export.json"
    path.write_text(json.dumps({"data": {"records": records}}), encoding="utf-8")
    assert load_export(path) == records
    with pytest.raises(DataError):
        extract_records({"nope": []})


def test_invalid_elapsed_discards_whole_current_chain():
    records = [
        rec("w1", "good", "2025-01-01T00:00:00Z", first=True),
        rec("w1", "good", "2025-01-02T00:00:00Z", elapsed=1),
        rec("w1", "good", "2025-01-03T00:00:00Z", elapsed=None),
        rec("w1", "good", "2025-01-04T00:00:00Z", first=True),
        rec("w1", "good", "2025-01-06T00:00:00Z", elapsed=2),
    ]
    dataset = build_dataset(records)
    # The first two records of the broken chain are discarded too, not counted.
    assert dataset.review_count == 2
    assert dataset.skipped_records == 3
    assert dataset.episodes[0].grades == (3, 3)
    assert dataset.episodes[0].elapsed_days == (2,)
