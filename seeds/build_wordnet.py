#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Build v2 word_examples / word_relations CSVs from WordNet 3.0 data files.

Source: WordNet 3.0 (Princeton), data.noun / data.verb / data.adj / data.adv.
Decision:
- Only words already in v2 words.csv are kept; relation/example pairs are filtered to that pool.
- word_examples: WordNet synset gloss examples, word-level (sense_no NULL),
  source='wordnet', sentence_zh NULL, is_pair=false.
- word_relations: synonym from same synset; antonym from '!' pointers,
  source='wordnet', confidence=0.90, audit_status='approved'.
- Symmetric pairs are canonicalized in the load SQL (LEAST/GREATEST);
  the CSV also stores sorted (min word_uid, max word_uid) to dedupe.
"""
from __future__ import annotations

import argparse
import csv
import json
import re
from collections import Counter
from pathlib import Path

FILE_POS = {
    "data.noun": ("n", "n"),
    "data.verb": ("v", "v"),
    "data.adj": ("a", "a"),
    "data.adv": ("r", "r"),
}
POS_ALIAS = {"s": "a", "a": "a", "n": "n", "v": "v", "r": "r"}
EXAMPLE_RE = re.compile(r'"([^"]+)"')


def load_word_uids(path: Path) -> dict[str, str]:
    out = {}
    with path.open(encoding="utf-8", newline="") as f:
        for row in csv.DictReader(f):
            out[row["lemma"].lower()] = row["word_uid"]
    return out


def parse_data_file(path: Path, file_pos: str, synsets: dict) -> None:
    with path.open(encoding="utf-8", errors="replace") as f:
        for line in f:
            if not line[:8].isdigit() or len(line) < 10:
                continue
            # split only the synset body and gloss; gloss can contain '|'? use first
            if " | " not in line:
                continue
            left, gloss = line.rstrip("\n").split(" | ", 1)
            parts = left.split()
            if len(parts) < 5:
                continue
            offset = parts[0]
            ss_type = parts[2]
            try:
                w_cnt = int(parts[3], 16)
            except ValueError:
                continue
            idx = 4
            words = []
            for _ in range(w_cnt):
                if idx + 1 >= len(parts):
                    break
                words.append(parts[idx].replace("_", " ").lower())
                idx += 2
            if len(words) != w_cnt:
                continue
            try:
                p_cnt = int(parts[idx])
            except (IndexError, ValueError):
                continue
            idx += 1
            pointers = []
            for _ in range(p_cnt):
                if idx + 3 >= len(parts):
                    break
                symbol = parts[idx]
                target_offset = parts[idx + 1]
                target_pos = parts[idx + 2]
                source_target = parts[idx + 3]
                pointers.append((symbol, target_pos, target_offset, source_target))
                idx += 4
            synsets[(file_pos, offset)] = {
                "pos": ss_type,
                "words": words,
                "pointers": pointers,
                "gloss": gloss,
            }


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--wordnet-dir", default="/tmp/wn/wordnet")
    ap.add_argument("--words", default="/tmp/v2load/words.csv")
    ap.add_argument("--out", default="/tmp/wordnetload")
    args = ap.parse_args()

    wndir = Path(args.wordnet_dir)
    outdir = Path(args.out)
    outdir.mkdir(parents=True, exist_ok=True)
    word_uids = load_word_uids(Path(args.words))
    stats = Counter()

    synsets: dict[tuple[str, str], dict] = {}
    for fname, (file_pos, _) in FILE_POS.items():
        parse_data_file(wndir / fname, file_pos, synsets)
    stats["synsets"] = len(synsets)

    # Examples: WordNet gloss examples attached to every in-pool lemma of the synset.
    examples = {}
    for (file_pos, offset), ss in synsets.items():
        exs = [m.group(1).strip() for m in EXAMPLE_RE.finditer(ss["gloss"])]
        if not exs:
            continue
        for w in ss["words"]:
            uid = word_uids.get(w)
            if not uid:
                continue
            for ex in exs:
                if not ex:
                    continue
                key = (uid, ex)
                if key in examples:
                    continue
                examples[key] = {
                    "word_uid": uid,
                    "sentence_en": ex,
                }

    # Relations: synset synonyms + '!' antonyms.
    synonyms = set()
    antonyms = set()
    missing_target = 0
    for (file_pos, offset), ss in synsets.items():
        words = list(dict.fromkeys(ss["words"]))
        pool = [word_uids[w] for w in words if w in word_uids]
        for i in range(len(pool)):
            for j in range(i + 1, len(pool)):
                a, b = sorted((pool[i], pool[j]))
                if a != b:
                    synonyms.add((a, b))
        for symbol, target_pos, target_offset, source_target in ss["pointers"]:
            if symbol != "!":
                continue
            target_pos = POS_ALIAS.get(target_pos, target_pos)
            target = synsets.get((target_pos, target_offset))
            if not target:
                missing_target += 1
                continue
            if len(source_target) < 4:
                continue
            try:
                sw = int(source_target[:2], 16) - 1
                tw = int(source_target[2:4], 16) - 1
            except ValueError:
                continue
            if sw < 0 or tw < 0 or sw >= len(ss["words"]) or tw >= len(target["words"]):
                continue
            a_uid = word_uids.get(ss["words"][sw])
            b_uid = word_uids.get(target["words"][tw])
            if not a_uid or not b_uid or a_uid == b_uid:
                continue
            a, b = sorted((a_uid, b_uid))
            antonyms.add((a, b))

    stats["examples"] = len(examples)
    stats["example_words"] = len({v["word_uid"] for v in examples.values()})
    stats["synonym_pairs"] = len(synonyms)
    stats["antonym_pairs"] = len(antonyms)
    stats["missing_antonym_targets"] = missing_target

    with (outdir / "wordnet_examples.csv").open("w", encoding="utf-8", newline="") as f:
        w = csv.DictWriter(f, fieldnames=["word_uid", "sentence_en"], lineterminator="\n")
        w.writeheader()
        for key in sorted(examples):
            w.writerow(examples[key])

    with (outdir / "wordnet_relations.csv").open("w", encoding="utf-8", newline="") as f:
        w = csv.writer(f, lineterminator="\n")
        w.writerow(["word_uid", "related_word_uid", "relation_type", "source", "confidence", "audit_status"])
        for a, b in sorted(synonyms):
            w.writerow([a, b, "synonym", "wordnet", "0.90", "approved"])
        for a, b in sorted(antonyms):
            w.writerow([a, b, "antonym", "wordnet", "0.90", "approved"])

    (outdir / "wordnet_stats.json").write_text(json.dumps(stats, ensure_ascii=False, indent=2), encoding="utf-8")
    print(json.dumps(stats, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
