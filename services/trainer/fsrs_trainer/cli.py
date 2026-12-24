"""Command line entry point for the offline FSRS-6 trainer."""

from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
from typing import Any, Sequence

import httpx

from .data import DataError, build_dataset, load_export, summarize_dataset
from .export import ExportError, fetch_reviews, import_model
from .train import InsufficientDataError, TrainConfig, train_dataset


TOKEN_ENV = "FSRS_TRAINER_TOKEN"


def _positive_int(text: str) -> int:
    value = int(text)
    if value <= 0:
        raise argparse.ArgumentTypeError("must be a positive integer")
    return value


def _git_sha() -> str:
    try:
        result = subprocess.run(
            ["git", "rev-parse", "HEAD"],
            cwd=Path(__file__).resolve().parents[3],
            capture_output=True, text=True, timeout=10,
        )
    except (OSError, subprocess.SubprocessError):
        return ""
    if result.returncode != 0:
        return ""
    return result.stdout.strip()


def _write_json(path: Path, payload: Any) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_name(path.name + ".tmp")
    temporary.write_text(json.dumps(payload, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    os.replace(temporary, path)


def _token_from(args: argparse.Namespace) -> str:
    return args.token or os.environ.get(TOKEN_ENV, "")


def _cmd_fetch(args: argparse.Namespace) -> int:
    token = _token_from(args)
    if not token:
        raise ValueError(f"--token or environment {TOKEN_ENV} is required")
    downloaded = fetch_reviews(
        reviews_url=args.reviews_url,
        token=token,
        user_id=args.user_id,
        since=args.since,
        until=args.until,
        page_size=args.page_size,
        timeout=args.timeout,
    )
    _write_json(args.out, downloaded)
    print(json.dumps({
        "out": str(args.out),
        "records": len(downloaded["records"]),
        "total": downloaded["total"],
        "user_id": downloaded["user_id"],
        "since": downloaded["since"],
        "until": downloaded["until"],
    }, ensure_ascii=False))
    return 0


def _cmd_train(args: argparse.Namespace) -> int:
    input_path = Path(args.input)
    output_path = Path(args.output)
    if input_path.resolve() == output_path.resolve():
        raise ValueError("--output must not overwrite --input")
    token = _token_from(args)
    if args.import_url and not token:
        raise ValueError(f"--import-url needs --token or environment {TOKEN_ENV}")

    records = load_export(input_path)
    dataset = build_dataset(records)
    summary = summarize_dataset(dataset)
    if not args.quiet:
        print("dataset: " + json.dumps(summary, ensure_ascii=False), file=sys.stderr)
    if dataset.skipped_records:
        print(f"warning: skipped {dataset.skipped_records} incomplete/mid-history records", file=sys.stderr)

    config = TrainConfig(
        holdout_fraction=args.holdout_fraction,
        epochs=args.epochs,
        learning_rate=args.learning_rate,
        patience=args.patience,
        seed=args.seed,
        device=args.device,
    )
    progress = None
    if not args.quiet:
        def progress(epoch: int, loss: float) -> None:
            print(f"epoch {epoch}: train_loss={loss:.6f}", file=sys.stderr)
    result = train_dataset(
        dataset,
        config,
        git_sha=args.git_sha if args.git_sha is not None else _git_sha(),
        progress=progress,
    )
    payload = result.model_payload(args.user_id)
    _write_json(output_path, payload)

    summary_out: dict[str, Any] = {
        "model_file": str(output_path.resolve()),
        "user_id": args.user_id,
        "holdout_rmse": round(result.holdout_rmse, 6),
        "baseline_rmse": round(result.baseline_rmse, 6),
        "improved_over_baseline": result.holdout_rmse < result.baseline_rmse,
        "train_rmse": round(result.train_rmse, 6),
        "train_events": result.train_events,
        "holdout_events": result.holdout_events,
        "epochs_run": result.epochs_run,
        "best_epoch": result.best_epoch,
        "device": result.device,
        "review_count": result.review_count,
        "word_count": result.word_count,
        "span_days": result.span_days,
        "data_until": result.data_until,
        "trained_at": result.trained_at,
    }
    if args.import_url:
        imported = import_model(
            import_url=args.import_url, token=token, payload=payload, timeout=args.timeout,
        )
        summary_out["import"] = imported
        if imported.get("is_active") is not False:
            raise RuntimeError("train-service answered import without is_active=false; verify the contract")
    if not args.quiet:
        print(f"best_epoch={result.best_epoch} holdout_rmse={result.holdout_rmse:.6f} baseline_rmse={result.baseline_rmse:.6f}", file=sys.stderr)
        if result.holdout_rmse >= result.baseline_rmse:
            print("warning: candidate does not beat baseline; it must not be switched active", file=sys.stderr)
    print(json.dumps(summary_out, ensure_ascii=False))
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="fsrs-trainer",
        description="Offline FSRS-6 trainer: export reviews -> fit weights -> model.json (candidate only).",
    )
    sub = parser.add_subparsers(dest="command", required=True)

    fetch = sub.add_parser("fetch", help="download all pages of the SRS review export")
    fetch.add_argument("--reviews-url", required=True, help="full URL of GET /srs/internal/reviews/export")
    fetch.add_argument("--user-id", required=True, type=_positive_int, help="numeric srs user id")
    fetch.add_argument("--since", required=True, help="inclusive RFC3339 lower bound")
    fetch.add_argument("--until", help="optional inclusive RFC3339 upper bound")
    fetch.add_argument("--out", required=True, type=Path)
    fetch.add_argument("--page-size", type=int, default=1000)
    fetch.add_argument("--timeout", type=float, default=60.0)
    fetch.add_argument("--token", help=f"service token (or env {TOKEN_ENV})")
    fetch.set_defaults(func=_cmd_fetch)

    train = sub.add_parser("train", help="fit weights from a downloaded export and write model.json")
    train.add_argument("--input", required=True, type=Path, help="local export JSON")
    train.add_argument("--user-id", required=True, help="user id echoed into model.json")
    train.add_argument("--output", required=True, type=Path)
    train.add_argument("--holdout-fraction", type=float, default=0.2)
    train.add_argument("--epochs", type=int, default=200)
    train.add_argument("--learning-rate", type=float, default=0.03)
    train.add_argument("--patience", type=int, default=50)
    train.add_argument("--seed", type=int, default=0)
    train.add_argument("--device", default="auto", help="auto | cpu | cuda | cuda:0 ...")
    train.add_argument("--git-sha", help="override git_sha; defaults to current HEAD")
    train.add_argument("--import-url", help="optional full URL of POST /train/internal/models/import")
    train.add_argument("--timeout", type=float, default=30.0)
    train.add_argument("--token", help=f"service token (or env {TOKEN_ENV})")
    train.add_argument("--quiet", action="store_true")
    train.set_defaults(func=_cmd_train)
    return parser


def main(argv: Sequence[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    try:
        return int(args.func(args))
    except (DataError, InsufficientDataError, ExportError, ValueError, RuntimeError, httpx.HTTPError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
