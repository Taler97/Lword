#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Build v2 word/srs/user CSV files from ECDICT CSV.

Decisions (2026-12-14):
- Pool: exam-tagged words OR bnc/frq rank <= 10000; affix rows excluded.
- Affix rows: word starts '-' or translation starts suf./pref.
- Form rows (exchange starts '0:'):
  * keep as a word only if it has an independent non-verb POS sense
    (e.g. abandoned adj., accounting n.);
  * otherwise keep only as a form of the lemma.
- Root: not loaded; standard words root_status=pending, non-standard done+NULL.
- Senses: sense_pos_rules.py (explicit tag / definition / fallback), domain labels structured.
- Forms: ECDICT exchange p/d/i/3/r/t/s; 0:/1: rows add forms to their lemma.
- freq_band: rank <=3000 -> 1, <=5000 -> 2, else 3; NULL rank -> NULL.
- word_uid: deterministic w_00000001... sorted by (rank, lemma); reruns keep UID on conflict.
- Books: static, one per exam tag; b_cet4 default.
- User: local user id=1, u_local; no learning data.
"""
from __future__ import annotations

import argparse
import csv
import hashlib
import json
import re
import sys
from collections import Counter, defaultdict
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from sense_pos_rules import analyze_row, detect_explicit, split_lines  # noqa: E402

POOL_TAGS = {"zk", "gk", "cet4", "cet6", "ky", "ielts", "toefl", "gre"}
TAG_BOOKS = {
    "zk": ("b_zk", "中考"),
    "gk": ("b_gk", "高考"),
    "cet4": ("b_cet4", "CET4"),
    "cet6": ("b_cet6", "CET6"),
    "ky": ("b_ky", "考研"),
    "ielts": ("b_ielts", "IELTS"),
    "toefl": ("b_toefl", "TOEFL"),
    "gre": ("b_gre", "GRE"),
}
FORM_TYPE = {
    "p": "past",
    "d": "past_participle",
    "i": "present_participle",
    "3": "third_person_singular",
    "r": "comparative",
    "t": "superlative",
    "s": "plural",
}
FORM_NOTE_RE = re.compile(r"的(?:现在分词|过去式|过去分词|复数|比较级|最高级|第三人称单数|变形)|复数形式")
PROPER_RE = re.compile(r"^\s*[\[［](?:人名|地名|国名|专名|商标)[\]］]")
ABBR_RE = re.compile(r"^\s*abbr\.", re.IGNORECASE)


def norm_form(text: str) -> str:
    s = (text or "").strip().replace("’", "'").replace("‘", "'")
    s = s.strip(" \t\r\n.,;:!?\"()[]{}")
    return s.lower()


def parse_rank(row: dict) -> int | None:
    bnc = (row.get("bnc") or "").strip()
    frq = (row.get("frq") or "").strip()
    if bnc.isdigit() and int(bnc) > 0:
        return int(bnc)
    if frq.isdigit() and int(frq) > 0:
        return 50000 + int(frq)
    return None


def band_of(rank: int | None) -> int | None:
    if rank is None:
        return None
    if rank <= 3000:
        return 1
    if rank <= 5000:
        return 2
    return 3


def wrap_phonetic(text: str) -> str:
    s = (text or "").strip()
    if not s:
        return ""
    if s.startswith("/") and s.endswith("/"):
        return s
    return "/" + s.strip("/") + "/"


def parse_tags(row: dict) -> list[str]:
    return sorted({t.lower() for t in (row.get("tag") or "").split() if t.strip()})


def parse_exchange(ex: str) -> dict[str, list[str]]:
    out: dict[str, list[str]] = defaultdict(list)
    for part in (ex or "").split("/"):
        if ":" not in part:
            continue
        code, vals = part.split(":", 1)
        code = code.strip()
        for val in vals.split(","):
            val = val.strip()
            if val:
                out[code].append(val)
    return out


def is_affix(word: str, translation: str) -> bool:
    return word.startswith("-") or translation.lstrip().startswith(("suf.", "pref."))


def has_nonverb_pos(translation: str) -> bool:
    """True if translation has an explicit non-verb POS line that is not a form note."""
    for line in split_lines(translation):
        if FORM_NOTE_RE.search(line):
            continue
        if line.startswith(("[", "［", "(", "（")):
            continue
        pos, _rest, multi = detect_explicit(line)
        if pos and not multi and pos not in ("v.", "abbr."):
            return True
    return False


def is_form_only(row: dict) -> bool:
    ex = (row.get("exchange") or "").strip()
    if not ex.startswith("0:"):
        return False
    translation = row.get("translation") or ""
    lines = split_lines(translation)
    if not lines:
        return True
    if lines[0].startswith(("(", "（")) and FORM_NOTE_RE.search(lines[0]):
        return True
    return not has_nonverb_pos(translation)


def entry_type_of(word: str, translation: str) -> str:
    if any(ch.isspace() for ch in word):
        return "phrase"
    first = (split_lines(translation) or [""])[0]
    if ABBR_RE.match(first):
        return "abbreviation"
    if PROPER_RE.match(first):
        return "proper_noun"
    return "word"


def pool_ok(row: dict) -> bool:
    tags = parse_tags(row)
    rank = parse_rank(row)
    return bool(set(tags) & POOL_TAGS) or (rank is not None and rank <= 10000)


def pg_array(values: list[str]) -> str:
    if not values:
        return "{}"
    escaped = []
    for v in values:
        s = str(v).replace("\\", "\\\\").replace('"', '\\"')
        escaped.append('"' + s + '"')
    return "{" + ",".join(escaped) + "}"


def norm_senses(row: dict, phonetic: str) -> list[dict]:
    out = analyze_row(row)
    original = out.get("senses", [])
    zh_lines = split_lines(row.get("translation") or "")
    en_lines = split_lines(row.get("definition") or "")
    aligned = len(zh_lines) == len(en_lines) and bool(zh_lines)

    senses = []
    for s in original:
        if s.get("kind") == "form_note":
            continue
        zh = (s.get("zh") or "").strip()
        if not zh or FORM_NOTE_RE.search(zh):
            continue
        if not s.get("pos"):
            continue
        item = {
            "no": len(senses) + 1,
            "pos": s["pos"],
            "pos_source": s.get("pos_source", "unknown"),
            "zh": zh,
            "kind": s.get("kind", "sense"),
            "needs_review": bool(s.get("needs_review", False)),
        }
        if s.get("domain"):
            item["domain"] = s["domain"]
            item["domain_zh"] = s.get("domain_zh")
        if phonetic:
            item["phonetic_uk"] = phonetic
        # English definition aligned by original line number
        if aligned:
            orig_no = s.get("no")
            if isinstance(orig_no, int) and 1 <= orig_no <= len(en_lines):
                en = en_lines[orig_no - 1].strip()
                if en:
                    item["en"] = en
        senses.append(item)
    return senses


def build_forms(row: dict, lemma: str, extra: list[tuple[str, str]]) -> tuple[list[dict], list[str]]:
    forms = []
    seen = set()

    def add(form: str, ftype: str, is_lemma: bool = False) -> None:
        n = norm_form(form)
        if not n:
            return
        if is_lemma:
            n = norm_form(lemma)
        if not is_lemma and n == norm_form(lemma):
            return
        key = (n, ftype, is_lemma)
        if key in seen:
            return
        seen.add(key)
        forms.append({"form": form, "norm": n, "type": ftype, "lemma": is_lemma})

    add(lemma, "lemma", is_lemma=True)
    codes = parse_exchange(row.get("exchange") or "")
    for code, values in codes.items():
        ftype = FORM_TYPE.get(code)
        if not ftype:
            continue
        for v in values:
            add(v, ftype)
    for form, ftype in extra:
        add(form, ftype)
    index = sorted({f["norm"] for f in forms})
    return forms, index


def sha256_row(row: dict) -> str:
    blob = json.dumps(row, ensure_ascii=False, sort_keys=True).encode("utf-8")
    return hashlib.sha256(blob).hexdigest()


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--ecdict", default="/tmp/ecd/ecdict.csv")
    ap.add_argument("--out", default="/tmp/v2load")
    args = ap.parse_args()

    src = Path(args.ecdict)
    outdir = Path(args.out)
    outdir.mkdir(parents=True, exist_ok=True)

    # Pass 1: candidates + form notes for lemmas.
    candidates = {}
    duplicate_words = 0
    source_rows = 0
    affix_rows = 0
    form_only_rows = 0
    with src.open(encoding="utf-8-sig", errors="replace", newline="") as f:
        reader = csv.DictReader(f)
        for row in reader:
            source_rows += 1
            word = (row.get("word") or "").strip()
            if not word:
                continue
            lemma = word.lower()
            translation = row.get("translation") or ""
            if is_affix(word, translation):
                affix_rows += 1
                continue
            if not pool_ok(row):
                continue
            if is_form_only(row):
                form_only_rows += 1
                continue
            if not translation.strip():
                continue
            if lemma in candidates:
                duplicate_words += 1
                continue
            candidates[lemma] = row

    # Pass 2: forms that must be attached to selected lemmas.
    extra_forms = defaultdict(list)
    with src.open(encoding="utf-8-sig", errors="replace", newline="") as f:
        reader = csv.DictReader(f)
        for row in reader:
            ex = (row.get("exchange") or "").strip()
            if not ex.startswith("0:"):
                continue
            word = (row.get("word") or "").strip()
            if not word:
                continue
            codes = parse_exchange(ex)
            lemma_refs = codes.get("0", [])
            if not lemma_refs:
                continue
            lemma = lemma_refs[0].strip().lower()
            if lemma not in candidates:
                continue
            form_codes = codes.get("1", [])
            if not form_codes:
                extra_forms[lemma].append((word, "variant"))
                continue
            for fc in form_codes:
                for ch in fc:
                    ftype = FORM_TYPE.get(ch)
                    if ftype:
                        extra_forms[lemma].append((word, ftype))

    # Sort: rank ascending (None last), then lemma.
    def sort_key(lemma: str):
        r = parse_rank(candidates[lemma])
        return (r is None, r if r is not None else 10**9, lemma)

    lemmas = sorted(candidates, key=sort_key)

    words_rows = []
    book_members = defaultdict(list)
    stats = Counter()
    uid = 0
    for lemma in lemmas:
        row = candidates[lemma]
        translation = row.get("translation") or ""
        phonetic_uk = wrap_phonetic(row.get("phonetic") or "")
        senses = norm_senses(row, phonetic_uk)
        if not senses:
            stats["skipped_no_sense"] += 1
            continue
        forms, form_index = build_forms(row, lemma, extra_forms.get(lemma, []))
        uid += 1
        word_uid = f"w_{uid:08d}"
        tags = parse_tags(row)
        rank = parse_rank(row)
        etype = entry_type_of(lemma, translation)
        audio = (row.get("audio") or "").strip()
        audio = audio if audio.startswith(("http://", "https://")) else ""
        source_hash = sha256_row(row)
        words_rows.append({
            "word_uid": word_uid,
            "lemma": lemma,
            "entry_type": etype,
            "phonetic_uk": phonetic_uk,
            "audio_url": audio,
            "freq_rank": rank,
            "freq_band": band_of(rank),
            "tags": pg_array(tags),
            "senses": json.dumps(senses, ensure_ascii=False, separators=(",", ":")),
            "forms": json.dumps(forms, ensure_ascii=False, separators=(",", ":")),
            "form_index": pg_array(form_index),
            "root_status": "pending" if etype == "word" else "done",
            "source": "ecdict",
            "source_key": lemma,
            "source_hash": source_hash,
        })
        for t in tags:
            if t in TAG_BOOKS:
                book_members[t].append(word_uid)
        stats["entry_" + etype] += 1
        stats["words"] += 1
        for s in senses:
            stats["sense"] += 1
            stats["pos_source_" + s["pos_source"]] += 1
            if s["needs_review"]:
                stats["needs_review"] += 1
            if s["kind"] == "domain":
                stats["domain"] += 1

    word_fields = [
        "word_uid", "lemma", "entry_type", "phonetic_uk", "audio_url",
        "freq_rank", "freq_band", "tags", "senses", "forms", "form_index",
        "root_status", "source", "source_key", "source_hash",
    ]
    with (outdir / "words.csv").open("w", encoding="utf-8", newline="") as f:
        w = csv.DictWriter(f, fieldnames=word_fields, lineterminator="\n")
        w.writeheader()
        w.writerows(words_rows)

    books = []
    for tag in TAG_BOOKS:
        if tag not in book_members:
            continue
        book_uid, name = TAG_BOOKS[tag]
        uids = book_members[tag]
        books.append({
            "book_uid": book_uid,
            "name": name,
            "category": "exam",
            "difficulty": "",
            "kind": "static",
            "rule": "",
            "word_uids": pg_array(uids),
            "total_count": len(uids),
        })
    book_fields = ["book_uid", "name", "category", "difficulty", "kind", "rule", "word_uids", "total_count"]
    with (outdir / "books.csv").open("w", encoding="utf-8", newline="") as f:
        w = csv.DictWriter(f, fieldnames=book_fields, lineterminator="\n")
        w.writeheader()
        w.writerows(books)

    default_book = "b_cet4" if any(b["book_uid"] == "b_cet4" for b in books) else (books[0]["book_uid"] if books else "")
    with (outdir / "users.csv").open("w", encoding="utf-8", newline="") as f:
        w = csv.writer(f, lineterminator="\n")
        w.writerow(["id", "user_uid", "email", "password_hash", "nickname"])
        w.writerow([1, "u_local", "local@retain.invalid", "!", "local"])
    with (outdir / "user_settings.csv").open("w", encoding="utf-8", newline="") as f:
        w = csv.writer(f, lineterminator="\n")
        w.writerow(["user_id", "daily_new_words", "current_book_uid", "auto_popup_discern", "hint_enabled", "fsrs_model_kind"])
        w.writerow([1, 20, default_book, "true", "true", "universal"])

    stats["source_rows"] = source_rows
    stats["pool_candidates"] = len(candidates)
    stats["affix_rows"] = affix_rows
    stats["form_only_rows"] = form_only_rows
    stats["duplicate_words"] = duplicate_words
    stats["books"] = len(books)
    stats["default_book"] = default_book
    (outdir / "stats.json").write_text(json.dumps(stats, ensure_ascii=False, indent=2), encoding="utf-8")
    print(json.dumps(stats, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
