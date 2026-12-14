"""把运行中的 user/srs/train 的 /openapi.json 落盘到 docs/api/，供前端对齐字段。

用法：
    python scripts/dump_openapi.py
    python scripts/dump_openapi.py --user http://127.0.0.1:8002 --srs http://127.0.0.1:8003 --train http://127.0.0.1:8005
"""

from __future__ import annotations

import argparse
import json
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / "docs" / "api"


def fetch(url: str) -> dict:
    with urllib.request.urlopen(url + "/openapi.json", timeout=10) as r:
        return json.load(r)


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--user", default="http://127.0.0.1:8002")
    ap.add_argument("--srs", default="http://127.0.0.1:8003")
    ap.add_argument("--train", default="http://127.0.0.1:8005")
    args = ap.parse_args()

    OUT.mkdir(parents=True, exist_ok=True)
    for name, base in (("user-service", args.user), ("srs-service", args.srs), ("train-service", args.train)):
        spec = fetch(base)
        path = OUT / f"{name}.openapi.json"
        path.write_text(json.dumps(spec, ensure_ascii=False, indent=2), encoding="utf-8")
        print(f"{name}: {len(spec['paths'])} paths -> {path.relative_to(ROOT)}")


if __name__ == "__main__":
    main()