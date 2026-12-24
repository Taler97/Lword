from __future__ import annotations

import json

from fsrs_trainer.cli import main
from fsrs_trainer.synthetic import make_synthetic_export


def test_train_cli_writes_model_payload_and_one_line_summary(tmp_path, capsys):
    export = make_synthetic_export(seed=17, word_count=8, min_reviews=4, max_reviews=6)
    source = tmp_path / "export.json"
    output = tmp_path / "model.json"
    source.write_text(json.dumps(export), encoding="utf-8")

    code = main([
        "train", "--input", str(source), "--user-id", "u_000017",
        "--output", str(output), "--device", "cpu", "--epochs", "3",
        "--patience", "2", "--quiet", "--git-sha", "test-sha",
    ])

    assert code == 0
    captured = capsys.readouterr()
    assert len(captured.out.strip().splitlines()) == 1
    summary = json.loads(captured.out)
    assert summary["model_file"] == str(output.resolve())
    assert summary["user_id"] == "u_000017"
    assert summary["device"] == "cpu"
    assert "model" not in summary  # only the compact summary is on stdout

    payload = json.loads(output.read_text(encoding="utf-8"))
    assert payload["user_id"] == "u_000017"
    assert payload["algorithm"] == "FSRS-6"
    assert len(payload["weights"]) == 21
    assert payload["git_sha"] == "test-sha"
    assert payload["review_count"] == summary["review_count"]
    assert payload["word_count"] == summary["word_count"]
    assert captured.err == ""
    assert not (tmp_path / "model.json.tmp").exists()


def test_train_cli_refuses_to_overwrite_its_input(tmp_path, capsys):
    path = tmp_path / "both.json"
    code = main([
        "train", "--input", str(path), "--user-id", "u_1",
        "--output", str(path),
    ])
    assert code == 2
    assert "must not overwrite" in capsys.readouterr().err


def test_train_cli_requires_token_for_optional_import(tmp_path, capsys, monkeypatch):
    monkeypatch.delenv("FSRS_TRAINER_TOKEN", raising=False)
    path = tmp_path / "x.json"
    code = main([
        "train", "--input", str(path), "--user-id", "u_1",
        "--output", str(tmp_path / "out.json"), "--import-url", "http://localhost/import",
    ])
    assert code == 2
    assert "FSRS_TRAINER_TOKEN" in capsys.readouterr().err
