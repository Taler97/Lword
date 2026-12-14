#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Build Tatoeba example CSVs for v2 words that have no WordNet example yet.

Source files (Tatoeba exports):
- eng_sentences.tsv.bz2   id, lang, text
- cmn_sentences.tsv.bz2   id, lang, text
- eng-cmn_links.tsv.bz2   eng_id, cmn_id

Decisions:
- Only target words with zero WordNet examples (target_uids.txt from DB).
- Max 3 examples per word; prefer sentences with a Chinese translation, then length near 10 tokens.
- sentence_zh is the Chinese Tatoeba translation; is_pair=true when present.
- sense_no=NULL; source='tatoeba'; defer per-sense alignment.
- Tatoeba does not provide synonyms/antonyms, so this pipeline does not touch word_relations.
"""
from __future__ import annotations

import argparse
import bz2
import csv
import json
import re
from collections import Counter
from pathlib import Path

TOKEN_RE = re.compile(r"[a-z]+(?:'[a-z]+)?")
STOPWORDS = {
    "a", "an", "the", "of", "to", "in", "on", "at", "for", "and", "or", "but",
    "is", "are", "was", "were", "be", "been", "being", "it", "this", "that",
    "these", "those", "he", "she", "they", "we", "you", "i", "his", "her",
    "their", "our", "your", "my", "me", "him", "them", "us", "as", "by",
    "with", "from", "not", "no", "do", "does", "did", "have", "has", "had",
}


def norm_form(text: str) -> str:
    s = (text or "").strip().replace("’", "'").replace("‘", "'")
    s = s.strip(" \t\r\n.,;:!?\"()[]{}")
    return s.lower()


def parse_pg_array(text: str) -> list[str]:
    s = (text or "").strip()
    if not s or s == "{}":
        return []
    if not (s.startswith("{") and s.endswith("}")):
        return []
    try:
        return json.loads("[" + s[1:-1] + "]")
    except json.JSONDecodeError:
        return []


def load_words(path: Path) -> dict[str, dict]:
    out = {}
    with path.open(encoding="utf-8", newline="") as f:
        for row in csv.DictReader(f):
            out[row["word_uid"]] = {
                "lemma": row["lemma"],
                "forms": parse_pg_array(row["form_index"]),
                "entry_type": row["entry_type"],
            }
    return out


def load_targets(path: Path) -> set[str]:
    return {line.strip() for line in path.read_text(encoding="utf-8").splitlines() if line.strip()}


def load_chinese(path: Path) -> dict[int, str]:
    out = {}
    with bz2.open(path, "rt", encoding="utf-8", errors="replace") as f:
        for line in f:
            parts = line.rstrip("\n").split("\t")
            if len(parts) >= 3 and parts[1] == "cmn":
                try:
                    out[int(parts[0])] = parts[2]
                except ValueError:
                    continue
    return out


def load_links(path: Path) -> dict[int, int]:
    out = {}
    with bz2.open(path, "rt", encoding="utf-8", errors="replace") as f:
        for line in f:
            parts = line.rstrip("\n").split("\t")
            if len(parts) < 2:
                continue
            try:
                eng, cmn = int(parts[0]), int(parts[1])
            except ValueError:
                continue
            out.setdefault(eng, cmn)
    return out


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--tatoeba-dir", default="/tmp/tatoeba")
    ap.add_argument("--words", default="/tmp/v2load/words.csv")
    ap.add_argument("--targets", default="/tmp/tatoeba/target_uids.txt")
    ap.add_argument("--out", default="/tmp/tatoebaload")
    args = ap.parse_args()

    base = Path(args.tatoeba_dir)
    outdir = Path(args.out)
    outdir.mkdir(parents=True, exist_ok=True)

    words = load_words(Path(args.words))
    targets = load_targets(Path(args.targets))
    cmn = load_chinese(base / "cmn_sentences.tsv.bz2")
    links = load_links(base / "eng-cmn_links.tsv.bz2")

    form_to_uids: dict[str, set[str]] = {}
    for uid in targets:
        info = words.get(uid)
        if not info:
            continue
        forms = [info["lemma"]] + info["forms"]
        for form in forms:
            n = norm_form(form)
            if len(n) < 2 or " " in n or n in STOPWORDS:
                continue
            form_to_uids.setdefault(n, set()).add(uid)

    best: dict[str, list[tuple]] = {}
    stats = Counter()
    stats["targets"] = len(targets)
    stats["matchable_targets"] = len({uid for uids in form_to_uids.values() for uid in uids})
    stats["english_sentences"] = 0
    stats["matched_sentences"] = 0

    with bz2.open(base / "eng_sentences.tsv.bz2", "rt", encoding="utf-8", errors="replace") as f:
        for line in f:
            parts = line.rstrip("\n").split("\t")
            if len(parts) < 3:
                continue
            try:
                sid = int(parts[0])
            except ValueError:
                continue
            stats["english_sentences"] += 1
            text = parts[2].strip()
            if not text or len(text) > 240:
                continue
            low = text.lower().replace("’", "'")
            tokens = TOKEN_RE.findall(low)
            n = len(tokens)
            if n < 5 or n > 30:
                continue
            if any(x in low for x in ("http://", "https://", "www.", "@", "#")):
                continue
            uids = set()
            for token in tokens:
                if token in form_to_uids:
                    uids.update(form_to_uids[token])
            if not uids:
                continue
            stats["matched_sentences"] += 1
            zh = cmn.get(links.get(sid, -1), "").strip()
            has_zh = 1 if zh else 0
            score = (has_zh, -abs(n - 10), -n, -sid)
            for uid in uids:
                bucket = best.setdefault(uid, [])
                entry = (score, text, zh)
                if len(bucket) < 3:
                    bucket.append(entry)
                    bucket.sort(reverse=True)
                elif score > bucket[-1][0]:
                    bucket[-1] = entry
                    bucket.sort(reverse=True)

    rows = []
    for uid, bucket in best.items():
        for score, text, zh in bucket:
            rows.append({
                "word_uid": uid,
                "sentence_en": text,
                "sentence_zh": zh,
                "is_pair": "true" if zh else "false",
            })

    rows.sort(key=lambda r: (r["word_uid"], r["sentence_en"]))
    with (outdir / "tatoeba_examples.csv").open("w", encoding="utf-8", newline="") as f:
        w = csv.DictWriter(
            f, fieldnames=["word_uid", "sentence_en", "sentence_zh", "is_pair"], lineterminator="\n"
        )
        w.writeheader()
        w.writerows(rows)

    stats["examples"] = len(rows)
    stats["covered_targets"] = len(best)
    stats["bilingual_examples"] = sum(1 for r in rows if r["sentence_zh"])
    stats["bilingual_targets"] = len({r["word_uid"] for r in rows if r["sentence_zh"]})
    stats["still_missing"] = len(targets) - len(best)
    (outdir / "tatoeba_stats.json").write_text(
        json.dumps(stats, ensure_ascii=False, indent=2), encoding="utf-8"
    )
    print(json.dumps(stats, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
