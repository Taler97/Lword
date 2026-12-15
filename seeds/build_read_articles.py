#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Build svc_read.articles seed SQL from public-domain Project Gutenberg texts.

Sources (public domain in the USA):
- Fifty Famous Stories Retold, James Baldwin, PG #18442
  https://www.gutenberg.org/ebooks/18442
- The Happy Prince and Other Tales, Oscar Wilde, PG #902
  https://www.gutenberg.org/ebooks/902

Inputs (not committed; put them in .local/read_src/):
- fifty_famous.txt / happy_prince.txt: Gutenberg plain text
- words_alpha.txt: English wordlist used only to repair old syllable hyphens
  (https://raw.githubusercontent.com/dwyl/english-words/master/words_alpha.txt)
- words.csv: `COPY (SELECT word_uid, lemma, array_to_json(form_index)
  FROM svc_word.words) TO STDOUT WITH (FORMAT csv)`

Output: seeds/load_read_articles.sql (idempotent upsert by article_uid).

article.body_json shape (v1):
  {
    "version": 1,
    "paragraphs": [
      {"sentences": [
        {"text": "...", "tokens": [
          {"text": "The", "start": 0, "end": 3,
           "lemma": "the", "word_uid": "w_00000001"}
        ]}
      ]}
    ]
  }
- Token start/end are character offsets (end exclusive) inside sentence text.
- Tokens contain words only; punctuation stays in sentence text.
- OOV words keep lemma=lowercased surface and word_uid=null.

lemma_index is keyed by word_uid and stores occurrence positions
[paragraph_idx, sentence_idx, token_idx] plus count; OOV words are absent.

Levels: seed articles are split into four quartiles by word count
(easy < moderate < challenging < hard); later imports can refine this.
"""
from __future__ import annotations

import argparse
import csv
import json
import re
from collections import defaultdict
from pathlib import Path

TOKEN_RE = re.compile(r"[A-Za-z]+(?:['’-][A-Za-z]+)*")
HYPHEN_TOKEN_RE = re.compile(
    r"[A-Za-z]+(?:['’][A-Za-z]+)*(?:-[A-Za-z]+(?:['’][A-Za-z]+)*)+"
)
IMAGE_RE = re.compile(r"\[(?:Illustration|Picture)[^\]]*\]", re.S)
SPACE_RE = re.compile(r"\s+")

ABBREVIATIONS = (
    "Mr", "Mrs", "Ms", "Dr", "St", "Jr", "Sr", "Capt", "Col", "Gen",
    "Lieut", "Rev", "Hon", "Mt", "No", "vs", "etc",
)


def read_lines(path: Path) -> list[str]:
    text = path.read_text(encoding="utf-8", errors="replace")
    start = text.find("*** START OF THE PROJECT GUTENBERG")
    end = text.find("*** END OF THE PROJECT GUTENBERG")
    if start == -1 or end == -1:
        raise ValueError(f"not a Project Gutenberg text: {path}")
    start = text.find("\n", start)
    return text[start + 1:end].splitlines()


def load_wordset(path: Path) -> set[str]:
    return {
        line.strip().lower()
        for line in path.read_text(encoding="utf-8", errors="replace").splitlines()
        if line.strip()
    }


def load_word_map(path: Path):
    uid_to_lemma: dict[str, str] = {}
    lemma_to_uid: dict[str, str] = {}
    form_to_uids: dict[str, set[str]] = defaultdict(set)
    with path.open(encoding="utf-8-sig", newline="") as f:
        for row in csv.reader(f):
            if len(row) < 2:
                continue
            uid = row[0].strip()
            lemma = row[1].strip()
            if not uid or not lemma:
                continue
            uid_to_lemma[uid] = lemma
            lemma_to_uid.setdefault(lemma.lower(), uid)
            try:
                forms = json.loads(row[2]) if len(row) > 2 and row[2] else []
            except json.JSONDecodeError:
                forms = []
            for form in forms:
                form_to_uids[str(form).lower()].add(uid)
    return uid_to_lemma, lemma_to_uid, form_to_uids


def map_token(surface: str, lemma_to_uid, form_to_uids, uid_to_lemma):
    low = surface.lower().replace("’", "'")
    if low in lemma_to_uid:
        uid = lemma_to_uid[low]
        return uid, uid_to_lemma[uid]
    uids = form_to_uids.get(low)
    if uids and len(uids) == 1:
        uid = next(iter(uids))
        return uid, uid_to_lemma[uid]
    base = re.sub(r"['’]s$", "", low)
    if base != low:
        if base in lemma_to_uid:
            uid = lemma_to_uid[base]
            return uid, uid_to_lemma[uid]
        uids = form_to_uids.get(base)
        if uids and len(uids) == 1:
            uid = next(iter(uids))
            return uid, uid_to_lemma[uid]
    return None, low


def rebuild_hyphenated(token: str, wordset: set[str], merge_capitalized: bool = False) -> str:
    """Repair old Gutenberg syllable hyphens while keeping real compounds."""
    possessive = ""
    base_token = token
    if base_token.endswith(("'s", "’s")):
        possessive = base_token[-2:]
        base_token = base_token[:-2]
    parts = base_token.split("-")
    # Preserve names with internal capitals such as Allin-a-Dale.
    if any(p[:1].isupper() for p in parts[1:]):
        return token
    clean_parts = [p.replace("'", "").replace("’", "") for p in parts]
    if merge_capitalized and base_token[:1].isupper():
        return "".join(clean_parts) + possessive
    merged = "".join(clean_parts)
    if merged.lower() in wordset:
        return merged + possessive

    n = len(clean_parts)
    memo: dict[int, list[str] | None] = {}

    def solve(i: int) -> list[str] | None:
        if i == n:
            return []
        if i in memo:
            return memo[i]
        for j in range(n, i, -1):
            seg = "".join(clean_parts[i:j])
            if seg.lower() in wordset:
                rest = solve(j)
                if rest is not None:
                    memo[i] = [seg] + rest
                    return memo[i]
        memo[i] = None
        return None

    groups = solve(0)
    if groups and len(groups) >= 2:
        return "-".join(groups) + possessive
    # Proper names such as Ca-nute / Wil-liam: no dictionary segmentation.
    return merged + possessive


def clean_paragraphs(
    raw_lines: list[str],
    wordset: set[str],
    merge_capitalized: bool = False,
) -> list[str]:
    groups: list[list[str]] = []
    cur: list[str] = []
    for raw in raw_lines:
        if raw.strip():
            cur.append(raw.rstrip())
        elif cur:
            groups.append(cur)
            cur = []
    if cur:
        groups.append(cur)

    paragraphs: list[str] = []
    for group in groups:
        joined = ""
        for line in group:
            line = line.strip()
            if not line:
                continue
            if not joined:
                joined = line
            elif joined.endswith("-"):
                joined += line
            else:
                joined += " " + line
        joined = IMAGE_RE.sub(" ", joined).replace("_", "")
        joined = re.sub(r"\[\d+\]", "", joined)
        joined = SPACE_RE.sub(" ", joined).strip()
        if not joined or not re.search(r"[A-Za-z]", joined):
            continue
        # Drop short all-caps section headings / poem titles / author lines.
        if joined == joined.upper() and len(joined) < 90:
            continue
        joined = HYPHEN_TOKEN_RE.sub(
            lambda m: rebuild_hyphenated(m.group(0), wordset, merge_capitalized),
            joined,
        )
        paragraphs.append(joined)
    return paragraphs


def split_sentences(text: str) -> list[str]:
    protected = text
    for abbr in ABBREVIATIONS:
        protected = re.sub(rf"\b{abbr}\.", abbr + "\u2024", protected)
    # Protect initials such as "J." / "A.".
    protected = re.sub(r"\b([A-Z])\.", lambda m: m.group(1) + "\u2024", protected)
    parts = re.split(r"(?<=[.!?])(?=[”\"')\]]*\s+[“\"'(\[]?[A-Z0-9])", protected)
    return [p.replace("\u2024", ".").strip() for p in parts if p.strip()]


def parse_fifty_famous(lines: list[str]):
    norm = lambda s: re.sub(r"[^a-z0-9]", "", s.lower())
    ci = next(i for i, l in enumerate(lines) if l.strip() == "CONTENTS.")
    stop = next(i for i, l in enumerate(lines) if l.strip() == "CONCERNING THESE STORIES.")
    titles = [l.strip() for l in lines[ci + 1:stop] if l.strip()]
    if len(titles) != 50:
        raise ValueError(f"expected 50 story titles, got {len(titles)}")

    body_start = next(
        i for i, l in enumerate(lines) if l.strip() == "FIFTY FAMOUS STORIES RETOLD."
    ) + 1
    heading_norm_to_idx: dict[str, int] = {}
    for i in range(body_start, len(lines)):
        s = lines[i].strip()
        if not s:
            continue
        n = norm(s)
        if n in {norm(t) for t in titles} and n not in heading_norm_to_idx:
            heading_norm_to_idx[n] = i
    if len(heading_norm_to_idx) != len(titles):
        missing = [t for t in titles if norm(t) not in heading_norm_to_idx]
        raise ValueError(f"missing story headings: {missing}")

    ordered = sorted(heading_norm_to_idx.items(), key=lambda kv: kv[1])
    title_by_norm = {norm(t): t for t in titles}
    stories = []
    for idx, (n, start) in enumerate(ordered):
        end = ordered[idx + 1][1] if idx + 1 < len(ordered) else len(lines)
        stories.append((title_by_norm[n], lines[start + 1:end]))
    return stories


def parse_happy_prince(lines: list[str]):
    norm = lambda s: re.sub(r"[^a-z0-9]", "", s.lower())
    titles = [
        "The Happy Prince",
        "The Nightingale and the Rose",
        "The Selfish Giant",
        "The Devoted Friend",
        "The Remarkable Rocket",
    ]
    heading_idx: dict[str, int] = {}
    for title in titles:
        hits = [i for i, l in enumerate(lines) if norm(l) == norm(title)]
        if not hits:
            raise ValueError(f"missing heading: {title}")
        heading_idx[title] = hits[-1]
    ordered = sorted(heading_idx.items(), key=lambda kv: kv[1])
    last_start = ordered[-1][1]
    end_idx = len(lines)
    for i in range(last_start, len(lines)):
        s = lines[i].strip()
        if "Printed by" in s or re.fullmatch(r"\*(\s*\*)+\s*", s):
            end_idx = i
            break
    stories = []
    for idx, (title, start) in enumerate(ordered):
        end = ordered[idx + 1][1] if idx + 1 < len(ordered) else end_idx
        stories.append((title, lines[start + 1:end]))
    return stories


def build_article(title, paragraphs, *, author, source_url, license_, word_maps):
    uid_to_lemma, lemma_to_uid, form_to_uids = word_maps
    body_paragraphs = []
    lemma_positions: dict[str, list[list[int]]] = defaultdict(list)
    word_count = 0
    for para in paragraphs:
        sentences_out = []
        for sentence in split_sentences(para):
            tokens_out = []
            for m in TOKEN_RE.finditer(sentence):
                surface = m.group(0)
                uid, lemma = map_token(surface, lemma_to_uid, form_to_uids, uid_to_lemma)
                tokens_out.append({
                    "text": surface,
                    "start": m.start(),
                    "end": m.end(),
                    "lemma": lemma,
                    "word_uid": uid,
                })
                word_count += 1
            if tokens_out:
                sentences_out.append({"text": sentence, "tokens": tokens_out})
        if sentences_out:
            para_idx = len(body_paragraphs)
            for sentence_idx, sentence in enumerate(sentences_out):
                for token_idx, token in enumerate(sentence["tokens"]):
                    if token["word_uid"]:
                        lemma_positions[token["word_uid"]].append(
                            [para_idx, sentence_idx, token_idx]
                        )
            body_paragraphs.append({"sentences": sentences_out})
    if not body_paragraphs:
        raise ValueError(f"empty article: {title}")

    lemma_index = {
        uid: {
            "lemma": uid_to_lemma.get(uid, ""),
            "count": len(positions),
            "positions": positions,
        }
        for uid, positions in sorted(lemma_positions.items())
    }
    body_json = {"version": 1, "paragraphs": body_paragraphs}
    return {
        "title": title.strip(),
        "body_json": body_json,
        "word_count": word_count,
        "lemma_index": lemma_index,
        "source": "builtin",
        "author": author,
        "source_url": source_url,
        "license": license_,
    }


def assign_levels(articles: list[dict]) -> None:
    order = sorted(range(len(articles)), key=lambda i: (articles[i]["word_count"], articles[i]["title"]))
    n = len(order)
    sizes = [n // 4 + (1 if i < n % 4 else 0) for i in range(4)]
    levels = ["easy", "moderate", "challenging", "hard"]
    pos = 0
    for level, size in zip(levels, sizes):
        for i in order[pos:pos + size]:
            articles[i]["level"] = level
        pos += size


def sql_str(value: str | None) -> str:
    if value is None:
        return "NULL"
    return "'" + value.replace("'", "''") + "'"


def dollar(text: str) -> str:
    for i in range(1000):
        tag = f"$json{i}$"
        if tag not in text:
            return f"{tag}{text}{tag}"
    raise ValueError("cannot quote text")


def validate(article: dict) -> None:
    body = article["body_json"]
    if body.get("version") != 1 or not body.get("paragraphs"):
        raise ValueError("bad body_json")
    total = 0
    for para in body["paragraphs"]:
        for sent in para["sentences"]:
            text = sent["text"]
            if not sent["tokens"]:
                raise ValueError("sentence without tokens")
            for tok in sent["tokens"]:
                total += 1
                if text[tok["start"]:tok["end"]] != tok["text"]:
                    raise ValueError(f"bad offsets: {tok} in {text!r}")
    if total != article["word_count"]:
        raise ValueError("word_count mismatch")
    if sum(v["count"] for v in article["lemma_index"].values()) > total:
        raise ValueError("lemma_index mismatch")


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--source-dir", default=".local/read_src")
    parser.add_argument("--out", default="seeds/load_read_articles.sql")
    args = parser.parse_args()

    src = Path(args.source_dir)
    wordset = load_wordset(src / "words_alpha.txt")
    word_maps = load_word_map(src / "words.csv")

    raw_articles = []
    for title, raw in parse_fifty_famous(read_lines(src / "fifty_famous.txt")):
        # This 1896 reader prints syllable hyphens everywhere, including proper
        # names (Eng-land, Ra-leigh); merge capitalized hyphenated tokens.
        paragraphs = clean_paragraphs(raw, wordset, merge_capitalized=True)
        raw_articles.append(build_article(
            title, paragraphs,
            author="James Baldwin",
            source_url="https://www.gutenberg.org/ebooks/18442",
            license_="public-domain-us",
            word_maps=word_maps,
        ))
    for title, raw in parse_happy_prince(read_lines(src / "happy_prince.txt")):
        paragraphs = clean_paragraphs(raw, wordset)
        raw_articles.append(build_article(
            title, paragraphs,
            author="Oscar Wilde",
            source_url="https://www.gutenberg.org/ebooks/902",
            license_="public-domain-us",
            word_maps=word_maps,
        ))

    for i, article in enumerate(raw_articles, 1):
        article["article_uid"] = f"a_{i:06d}"
    assign_levels(raw_articles)
    for article in raw_articles:
        validate(article)

    sql = [
        "\\set ON_ERROR_STOP on",
        "",
        "-- ============================================================",
        "-- 阅读文章 seed：Project Gutenberg 公版文本",
        "-- 来源：Fifty Famous Stories Retold (PG #18442, James Baldwin)",
        "--       The Happy Prince and Other Tales (PG #902, Oscar Wilde)",
        "-- 许可：public-domain-us；author / source_url / license 三列记录署名与出处",
        "-- 生成：seeds/build_read_articles.py（不要手改本文件）",
        "-- 幂等：按 article_uid upsert；只写 svc_read.articles",
        "-- ============================================================",
        "",
        "\\connect svc_read",
        "SET ROLE svc_read;",
        "BEGIN;",
        "",
    ]
    for a in raw_articles:
        body = json.dumps(a["body_json"], ensure_ascii=False, separators=(",", ":"))
        index = json.dumps(a["lemma_index"], ensure_ascii=False, separators=(",", ":"))
        sql.extend([
            "INSERT INTO articles (article_uid, title, body_json, word_count, lemma_index, level, source, author, source_url, license)",
            "VALUES ("
            f"{sql_str(a['article_uid'])}, {sql_str(a['title'])}, {dollar(body)}::jsonb, "
            f"{a['word_count']}, {dollar(index)}::jsonb, {sql_str(a['level'])}, "
            f"{sql_str(a['source'])}, {sql_str(a['author'])}, {sql_str(a['source_url'])}, {sql_str(a['license'])}",
            ")",
            "ON CONFLICT (article_uid) DO UPDATE SET",
            "    title = EXCLUDED.title,",
            "    body_json = EXCLUDED.body_json,",
            "    word_count = EXCLUDED.word_count,",
            "    lemma_index = EXCLUDED.lemma_index,",
            "    level = EXCLUDED.level,",
            "    source = EXCLUDED.source,",
            "    author = EXCLUDED.author,",
            "    source_url = EXCLUDED.source_url,",
            "    license = EXCLUDED.license;",
            "",
        ])
    sql.extend(["COMMIT;", ""])

    out = Path(args.out)
    out.write_text("\n".join(sql), encoding="utf-8", newline="\n")

    by_level = defaultdict(int)
    for a in raw_articles:
        by_level[a["level"]] += 1
    print(f"wrote {len(raw_articles)} articles -> {out}")
    print("levels:", dict(by_level))
    print("words:", sum(a["word_count"] for a in raw_articles))
    for a in raw_articles[:3]:
        print(a["article_uid"], a["level"], a["word_count"], a["title"])


if __name__ == "__main__":
    main()
