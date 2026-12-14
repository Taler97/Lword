#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""ECDICT 释义 → 义项级词性：保守规则 + 兜底，保证义项不为空。

优先级：

0. 先把 ECDICT 的字面量 `\\n`（反斜杠 + n）归一成真换行。
1. 行首显式词性：n. / v. / adj. / adv. / 名词 / 动词 ...
2. 整词只有一个词性（ECDICT pos 分布只有一种）→ 所有释义行都用它。
3. 多词性、且中文释义行与英文 definition 行数对齐 → 用英文句式推断：
   "to ..." → v.；"a/an/the ..." → n.；"of/relating to/having ..." → adj.；
   "in a ... manner" → adv.

以上都没有时，按下面的顺序兜底，**不把义项留空**：

4. 领域标签 `[计]` / `[医]` / `[网络]`：优先 n.，否则取该词已有词性里的多数。
5. 该词已有显式词性：取多数。
6. 词尾后缀：-tion/-ness/-ment → n.；-ful/-less/-ous/-able → adj.；
   -ly → adv.（有例外表）；-ize/-ise/-ify → v.。
7. ECDICT pos 分布：取占比最高的词性。
8. 最后默认 n.。

每一条兜底都带 `pos_source` 和 `needs_review=true`，方便抽检；`form_note` 不是义项，可以没有词性。

用法：
  python seeds/sense_pos_rules.py --self-test
  python seeds/sense_pos_rules.py --input ecdict.csv --limit 200
  python seeds/sense_pos_rules.py --input ecdict.csv --limit 200 --json
"""
from __future__ import annotations

import argparse
import csv
import json
import re
import sys
from collections import Counter
from pathlib import Path

# ---------------------------------------------------------------- 词性映射

POS_MAP = {
    "n": "n.",
    "v": "v.",
    "vt": "v.",
    "vi": "v.",
    "a": "adj.",
    "adj": "adj.",
    "ad": "adv.",
    "adv": "adv.",
    "p": "prep.",
    "prep": "prep.",
    "c": "conj.",
    "conj": "conj.",
    "pron": "pron.",
    "num": "num.",
    "art": "art.",
    "interj": "int.",
    "int": "int.",
    "aux": "aux.",
    "abbr": "abbr.",
}

CN_MAP = {
    "名词": "n.",
    "动词": "v.",
    "及物动词": "v.",
    "不及物动词": "v.",
    "形容词": "adj.",
    "副词": "adv.",
    "介词": "prep.",
    "连词": "conj.",
    "代词": "pron.",
    "数词": "num.",
    "冠词": "art.",
    "感叹词": "int.",
    "助词": "aux.",
}

POS_ORDER = ["n.", "v.", "adj.", "adv.", "prep.", "conj.", "pron.", "num.", "art.", "int.", "aux.", "abbr."]

# 行首带点的词性，如 "n. 记录" / "adj. 轻的" / "n.&v. ..."
LATIN_TAG_RE = re.compile(
    r"^\s*(?P<tag>n|v|vt|vi|adj|adv|ad|a|prep|conj|pron|num|art|interj|int|aux|abbr)\.\s*",
    re.IGNORECASE,
)
# 行首不带点但带空格，如 "n 记录"（不匹配 a，避免误伤）
LATIN_TAG_SPACE_RE = re.compile(
    r"^\s*(?P<tag>n|v|vt|vi|adj|adv|ad|prep|conj|pron|num|art|interj|int|aux|abbr)\s+",
    re.IGNORECASE,
)
CN_TAG_RE = re.compile(
    r"^\s*(?P<tag>名词|动词|及物动词|不及物动词|形容词|副词|介词|连词|代词|数词|冠词|感叹词|助词)\s*[.．]?\s*"
)
# 一行里出现多个词性：n.&v. / n./v. / 名词/动词
MULTI_LATIN_RE = re.compile(
    r"^[&/、]\s*(?:n|v|vt|vi|adj|adv|ad|a|prep|conj|pron|num|art|interj|int|aux|abbr)\b",
    re.IGNORECASE,
)
MULTI_CN_RE = re.compile(r"^[&/、]\s*(?:名词|动词|形容词|副词|介词|连词|代词|数词|冠词|感叹词)")

# (过去式) went / 过去式：went —— 这些不是义项，是词形说明
FORM_NOTE_RE = re.compile(
    r"^\s*[（(]?\s*(过去式|过去分词|现在分词|复数|比较级|最高级|第三人称单数)\s*[）)]?\s*[:：]?"
)

DEF_VERB_RE = re.compile(r"^to\b", re.IGNORECASE)
DEF_NOUN_RE = re.compile(r"^(a|an|the)\b", re.IGNORECASE)
DEF_ADJ_RE = re.compile(
    r"^(of|relating to|having|being|characterized by|denoting|used to describe)\b",
    re.IGNORECASE,
)
DEF_ADV_RE = re.compile(r"^in a .* manner$", re.IGNORECASE)

# 词典的领域标签：[计] 计算机、[医] 医学、[网络] 网络释义 ...
DOMAIN_MAP = {
    "计": "计算机",
    "医": "医学",
    "化": "化学",
    "物": "物理",
    "数": "数学",
    "法": "法律",
    "经": "经济",
    "网络": "网络",
    "地名": "地名",
    "人名": "人名",
    "电": "电子",
    "机": "机械",
    "军": "军事",
    "体": "体育",
    "音": "音乐",
    "语": "语言",
    "生": "生物",
    "建": "建筑",
    "农": "农业",
    "宗": "宗教",
    "哲": "哲学",
    "心": "心理",
    "商": "商业",
    "纺": "纺织",
    "冶": "冶金",
    "航": "航空",
    "海": "航海",
    "兽医": "兽医",
}
DOMAIN_RE = re.compile(r"^\s*[\[［]([^\]］]+)[\]］]\s*")

# 只收“强后缀”；-al/-ic/-ary/-ent/-er/-ed/-ing 这些歧义太大，不做后缀判断
STRONG_SUFFIXES = [
    ("ability", "n."), ("ibility", "n."), ("ology", "n."), ("ography", "n."),
    ("ation", "n."), ("ition", "n."), ("ution", "n."), ("tion", "n."), ("sion", "n."),
    ("ment", "n."), ("ness", "n."), ("ity", "n."), ("ism", "n."), ("ship", "n."),
    ("hood", "n."), ("dom", "n."),
    ("ical", "adj."), ("ful", "adj."), ("less", "adj."), ("ous", "adj."),
    ("able", "adj."), ("ible", "adj."),
    ("ly", "adv."),
    ("ize", "v."), ("ise", "v."), ("ify", "v."),
]

# 后缀误伤的覆盖表：明确指定或明确放弃
SUFFIX_OVERRIDES: dict[str, dict[str, str | None]] = {
    "ly": {
        # 形容词
        "friendly": "adj.", "likely": "adj.", "lovely": "adj.", "lonely": "adj.",
        "ugly": "adj.", "silly": "adj.", "early": "adj.", "daily": "adj.",
        "weekly": "adj.", "monthly": "adj.", "yearly": "adj.", "only": "adj.",
        "holy": "adj.", "costly": "adj.", "deadly": "adj.", "lively": "adj.",
        "elderly": "adj.", "orderly": "adj.", "scholarly": "adj.", "cowardly": "adj.",
        "curly": "adj.", "oily": "adj.", "woolly": "adj.", "chilly": "adj.",
        "ghastly": "adj.", "kindly": "adj.", "leisurely": "adj.", "manly": "adj.",
        "nightly": "adj.", "princely": "adj.", "seemly": "adj.", "shapely": "adj.",
        "surly": "adj.", "timely": "adj.", "unfriendly": "adj.", "unlikely": "adj.",
        "worldly": "adj.", "homely": "adj.", "comely": "adj.", "beastly": "adj.",
        "burly": "adj.", "dastardly": "adj.", "disorderly": "adj.", "fatherly": "adj.",
        "gentlemanly": "adj.", "heavenly": "adj.", "jolly": "adj.", "motherly": "adj.",
        "neighborly": "adj.", "painterly": "adj.", "pearly": "adj.", "prickly": "adj.",
        "queenly": "adj.", "rascally": "adj.", "sickly": "adj.", "sisterly": "adj.",
        "sprightly": "adj.", "stately": "adj.", "steely": "adj.", "wifely": "adj.",
        "wily": "adj.", "womanly": "adj.",
        # 动词
        "apply": "v.", "reply": "v.", "supply": "v.", "rely": "v.",
        "imply": "v.", "comply": "v.", "multiply": "v.",
    },
    "able": {"table": None, "cable": None, "fable": None, "sable": None,
             "stable": None, "vegetable": None, "variable": None,
             "constable": None, "syllable": None},
    "ible": {"bible": None},
    "ful": {"handful": None, "mouthful": None, "spoonful": None, "cupful": None,
            "bagful": None, "armful": None, "bucketful": None, "plateful": None,
            "roomful": None, "shovelful": None, "fistful": None, "houseful": None},
    "ise": {"wise": "adj.", "otherwise": "adv.", "likewise": "adv.",
            "clockwise": "adv.", "noise": "n.", "poise": "n.", "promise": "n.",
            "premise": "n.", "surprise": "n.", "exercise": "n.",
            "merchandise": "n."},
    "ize": {"size": "n.", "prize": "n.", "seize": "v.", "maize": "n."},
    "ist": {"exist": "v.", "consist": "v.", "insist": "v.", "persist": "v.",
            "resist": "v.", "assist": "v.", "desist": "v.", "subsist": "v."},
    "dom": {"random": "adj.", "seldom": "adv."},
}

CONFIDENCE = {
    "explicit": 0.99,
    "definition": 0.7,
    "single_pos": 0.9,
    "domain_default": 0.4,
    "word_majority": 0.5,
    "suffix": 0.6,
    "word_pos": 0.5,
    "default": 0.1,
    "form_note": 0.95,
}

FALLBACK_SOURCES = {"domain_default", "word_majority", "suffix", "word_pos", "default"}


# ---------------------------------------------------------------- 解析函数

def split_lines(text: str) -> list[str]:
    """ECDICT 的 translation / definition 都是每行一条。"""
    if not text:
        return []
    # 真实 ECDICT 里大量用字面量 "\\n" 分隔（不是真换行），先归一
    text = text.replace("\\r\\n", "\n").replace("\\n", "\n")
    out = []
    for raw in text.replace("\r\n", "\n").replace("\r", "\n").split("\n"):
        line = raw.strip()
        if line:
            out.append(line)
    return out


def strip_colon(text: str) -> str:
    return re.sub(r"^[:：]\s*", "", text).strip()


def parse_pos_dist(raw: str) -> dict[str, float]:
    """'n:46/v:54' → {'n.': 46.0, 'v.': 54.0}"""
    out: dict[str, float] = {}
    for part in (raw or "").split("/"):
        part = part.strip()
        if not part:
            continue
        if ":" in part:
            key, value = part.split(":", 1)
        else:
            key, value = part, "1"
        pos = POS_MAP.get(key.strip().lower())
        if not pos:
            continue
        try:
            ratio = float(value)
        except ValueError:
            continue
        if ratio > 0:
            out[pos] = out.get(pos, 0.0) + ratio
    return out


def pick_dominant(counts: dict[str, float] | Counter) -> str | None:
    if not counts:
        return None
    return sorted(
        counts,
        key=lambda p: (-counts[p], POS_ORDER.index(p) if p in POS_ORDER else 99),
    )[0]


def detect_explicit(line: str) -> tuple[str | None, str, bool]:
    """返回 (pos, 去掉词性后的释义, 是否一行多词性)。"""
    m = CN_TAG_RE.match(line)
    if m:
        rest = line[m.end():].strip()
        if MULTI_CN_RE.match(rest) or MULTI_LATIN_RE.match(rest):
            return None, line, True
        return CN_MAP[m.group("tag")], strip_colon(rest), False

    for regex in (LATIN_TAG_RE, LATIN_TAG_SPACE_RE):
        m = regex.match(line)
        if not m:
            continue
        rest = line[m.end():].strip()
        if MULTI_CN_RE.match(rest) or MULTI_LATIN_RE.match(rest):
            return None, line, True
        pos = POS_MAP.get(m.group("tag").lower())
        if pos:
            return pos, strip_colon(rest), False
        return None, line, False

    return None, line, False


def infer_from_definition(text: str, candidates: dict[str, float]) -> str | None:
    """只在英中行数对齐时调用。推断出的词性必须在 ECDICT pos 候选里。"""
    text = text.strip()
    if DEF_VERB_RE.match(text):
        pos = "v."
    elif DEF_NOUN_RE.match(text):
        pos = "n."
    elif DEF_ADJ_RE.match(text):
        pos = "adj."
    elif DEF_ADV_RE.match(text):
        pos = "adv."
    else:
        return None

    if candidates and pos not in candidates:
        return None
    return pos


def suffix_pos(word: str) -> str | None:
    """保守的后缀判断；歧义后缀不做。"""
    w = word.lower().strip()
    if len(w) < 4:
        return None
    for suffix, pos in STRONG_SUFFIXES:
        if not w.endswith(suffix):
            continue
        overrides = SUFFIX_OVERRIDES.get(suffix, {})
        if w in overrides:
            return overrides[w]  # None 表示这个后缀在这里不可信
        return pos
    return None


def is_domain_label(line: str) -> bool:
    return line.startswith("[") or line.startswith("［")


def fallback_pos(
    record: dict,
    word: str,
    known_counts: Counter,
    candidates: dict[str, float],
    suffix: str | None,
) -> tuple[str, str]:
    """返回 (pos, source)。保证 kind=sense/domain 的行不会拿到 None。"""
    if record["kind"] == "domain":
        if "n." in known_counts:
            return "n.", "domain_default"
        dominant = pick_dominant(known_counts)
        if dominant:
            return dominant, "domain_default"
        if len(candidates) == 1:
            return next(iter(candidates)), "single_pos"
        if suffix:
            return suffix, "suffix"
        dominant = pick_dominant(candidates)
        if dominant:
            return dominant, "word_pos"
        return "n.", "default"

    if len(candidates) == 1:
        return next(iter(candidates)), "single_pos"
    dominant = pick_dominant(known_counts)
    if dominant:
        return dominant, "word_majority"
    if suffix:
        return suffix, "suffix"
    dominant = pick_dominant(candidates)
    if dominant:
        return dominant, "word_pos"
    return "n.", "default"


def analyze_row(row: dict) -> dict:
    word = (row.get("word") or "").strip()
    zh_lines = split_lines(row.get("translation") or "")
    en_lines = split_lines(row.get("definition") or "")
    candidates = parse_pos_dist(row.get("pos") or "")

    records: list[dict] = []
    for idx, line in enumerate(zh_lines, start=1):
        if FORM_NOTE_RE.match(line):
            records.append({
                "no": idx, "pos": None, "zh": line, "kind": "form_note",
                "source": "form_note", "confidence": CONFIDENCE["form_note"],
            })
            continue

        pos, rest, multi = detect_explicit(line)
        if multi:
            records.append({
                "no": idx, "pos": None, "zh": line, "kind": "sense",
                "source": "unknown", "reason": "multi_tag",
            })
            continue
        if pos:
            m = DOMAIN_RE.match(rest)
            if m:
                code = m.group(1).strip()
                records.append({
                    "no": idx, "pos": pos, "zh": rest[m.end():].strip(),
                    "kind": "domain", "source": "explicit",
                    "confidence": CONFIDENCE["explicit"],
                    "domain": code, "domain_zh": DOMAIN_MAP.get(code, code),
                })
            else:
                records.append({
                    "no": idx, "pos": pos, "zh": rest, "kind": "sense",
                    "source": "explicit", "confidence": CONFIDENCE["explicit"],
                })
            continue
        if is_domain_label(line):
            m = DOMAIN_RE.match(line)
            code = m.group(1).strip() if m else None
            rest = line[m.end():].strip() if m else line
            domain_zh = DOMAIN_MAP.get(code, code) if code else None

            pos2, rest2, multi2 = detect_explicit(rest)
            if multi2:
                records.append({
                    "no": idx, "pos": None, "zh": rest, "kind": "domain",
                    "source": "unknown", "reason": "multi_tag",
                    "domain": code, "domain_zh": domain_zh,
                })
            elif pos2:
                records.append({
                    "no": idx, "pos": pos2, "zh": rest2, "kind": "domain",
                    "source": "explicit", "confidence": CONFIDENCE["explicit"],
                    "domain": code, "domain_zh": domain_zh,
                })
            else:
                records.append({
                    "no": idx, "pos": None, "zh": rest, "kind": "domain",
                    "source": "unknown", "reason": "domain",
                    "domain": code, "domain_zh": domain_zh,
                })
            continue
        if len(en_lines) == len(zh_lines):
            inferred = infer_from_definition(en_lines[idx - 1], candidates)
            if inferred:
                records.append({
                    "no": idx, "pos": inferred, "zh": line, "kind": "sense",
                    "source": "definition", "confidence": CONFIDENCE["definition"],
                })
                continue

        records.append({
            "no": idx, "pos": None, "zh": line, "kind": "sense",
            "source": "unknown", "reason": "no_signal",
        })

    known_counts: Counter = Counter(
        r["pos"] for r in records if r["source"] == "explicit" and r["pos"]
    )
    suffix = suffix_pos(word)

    for r in records:
        if r["kind"] == "form_note" or r["pos"] is not None:
            continue
        pos, source = fallback_pos(r, word, known_counts, candidates, suffix)
        r["pos"] = pos
        r["source"] = source
        r["confidence"] = CONFIDENCE[source]
        r["needs_review"] = True

    counts = Counter(r["source"] for r in records)
    for key in CONFIDENCE:
        counts.setdefault(key, 0)

    out_senses = []
    for r in records:
        item = {
            "no": r["no"],
            "pos": r["pos"],
            "pos_source": r["source"],
            "zh": r["zh"],
            "kind": r["kind"],
            "confidence": r["confidence"],
            "needs_review": r.get("needs_review", False),
        }
        if r.get("domain"):
            item["domain"] = r["domain"]
            item["domain_zh"] = r["domain_zh"]
        out_senses.append(item)

    return {
        "word": word,
        "pos_dist": candidates,
        "senses": out_senses,
        "counts": dict(counts),
        "fallback_reasons": Counter(r.get("reason") for r in records if r.get("reason")),
    }


# ---------------------------------------------------------------- 报告

def print_report(results: list[dict]) -> None:
    total = sum(len(r["senses"]) for r in results)
    counts = Counter()
    for r in results:
        counts.update(r["counts"])
    reasons = Counter()
    for r in results:
        reasons.update(r["fallback_reasons"])

    resolved = counts["explicit"] + counts["definition"] + counts["single_pos"]
    fallback = sum(counts[k] for k in FALLBACK_SOURCES)
    form_notes = counts["form_note"]

    print(f"\n{'word':<20} {'pos':<28} sense")
    print("-" * 72)
    for r in results:
        dist = ", ".join(f"{k}:{v:g}" for k, v in sorted(r["pos_dist"].items())) or "-"
        print(f"\n{r['word']}  [{dist}]")
        for s in r["senses"]:
            pos = s["pos"] or "-"
            flag = " *" if s["needs_review"] else ""
            print(f"  {pos:<6} [{s['pos_source']:<12}] {s['zh']}{flag}")

    print("\n" + "=" * 72)
    print(f"释义行: {total}")
    for key in ("explicit", "definition", "single_pos", "domain_default",
                "word_majority", "suffix", "word_pos", "default", "form_note"):
        print(f"  {key:<14} {counts[key]}")
    if total:
        print(f"  直接归属        {resolved}  ({resolved / total:.1%})")
        print(f"  兜底            {fallback}  ({fallback / total:.1%})")
        print(f"  词形说明        {form_notes}  ({form_notes / total:.1%})")
        print(f"  未归属义项      {total - resolved - fallback - form_notes}")
    if reasons:
        print("  兜底原因: " + ", ".join(f"{k}:{v}" for k, v in reasons.items()))
    print("  * = needs_review")


# ---------------------------------------------------------------- 自测

EXPECTED = {
    "record": ["n.", "v."],
    "light": ["n.", "adj.", "v."],
    "fast": ["adj.", "adv."],
    "book": ["n.", "v."],
    "run": ["v.", "n."],
    "bank": ["n.", "n."],
    "happy": ["adj."],
    "quickly": ["adv."],
    "the": ["art."],
    "and": ["conj."],
    "abandoned": ["adj."],
    "perceive": ["v."],
    "fuse": ["n.", "v."],
    "care": ["v.", "n."],
    "give up": ["v."],
    "address": ["n.", "v.", "n."],
    "server": ["n."],
    "a": ["art.", "art."],
    "alas": ["int."],
    "mystery": ["n.", "n."],
    "charge": ["v.", "v.", "v."],
    "read": ["n."],
    "go": [None],
    "blorp": ["n."],
}


def read_rows(path: Path) -> list[dict]:
    with open(path, encoding="utf-8-sig", newline="") as f:
        return list(csv.DictReader(f))


def self_test() -> int:
    path = Path(__file__).resolve().parent / "fixtures" / "ecdict_sense_sample.csv"
    if not path.exists():
        print(f"fixture missing: {path}", file=sys.stderr)
        return 2

    rows = read_rows(path)
    results = {r["word"]: r for r in (analyze_row(row) for row in rows)}
    errors = []

    for word, expected in EXPECTED.items():
        if word not in results:
            errors.append(f"{word}: missing from fixture")
            continue
        got = [s["pos"] for s in results[word]["senses"]]
        if got != expected:
            errors.append(f"{word}: expected {expected}, got {got}")

    # 除了 form_note，不允许义项没有词性
    for word, result in results.items():
        for s in result["senses"]:
            if s["kind"] != "form_note" and not s["pos"]:
                errors.append(f"{word}: sense without pos: {s['zh'][:30]}")

    if results.get("fuse", {}).get("senses"):
        sources = [s["pos_source"] for s in results["fuse"]["senses"]]
        if sources != ["definition", "definition"]:
            errors.append(f"fuse: expected definition/definition, got {sources}")

    if results.get("read", {}).get("senses"):
        if results["read"]["senses"][0]["pos_source"] != "word_pos":
            errors.append("read: expected word_pos fallback")

    if results.get("address", {}).get("senses"):
        last = results["address"]["senses"][-1]
        if last["pos_source"] != "domain_default":
            errors.append("address: expected domain_default for [计] line")
        if last.get("domain") != "计" or last.get("domain_zh") != "计算机":
            errors.append("address: expected domain 计/计算机")
        if last["zh"] != "地址":
            errors.append(f"address: expected stripped zh, got {last['zh']!r}")

    if results.get("server", {}).get("senses"):
        s = results["server"]["senses"][0]
        if s["pos_source"] != "explicit":
            errors.append("server: expected explicit n. after [计]")
        if s.get("domain_zh") != "计算机" or s["zh"] != "服务器":
            errors.append("server: expected domain 计算机 / zh 服务器")

    if results.get("a", {}).get("senses"):
        s = results["a"]["senses"][-1]
        if s["pos_source"] != "explicit" or s.get("domain_zh") != "计算机":
            errors.append("a: expected explicit art. + domain 计算机 after POS")
        if s["zh"] != "累加器":
            errors.append(f"a: expected stripped zh 累加器, got {s['zh']!r}")

    if results.get("go", {}).get("senses"):
        if results["go"]["senses"][0]["kind"] != "form_note":
            errors.append("go: expected form_note kind")

    if results.get("blorp", {}).get("senses"):
        if results["blorp"]["senses"][0]["pos_source"] != "default":
            errors.append("blorp: expected default fallback")

    if errors:
        print("FAIL")
        for e in errors:
            print(" -", e)
        return 1

    print(f"OK: {len(EXPECTED)} words, {sum(len(v) for v in EXPECTED.values())} lines")
    print("  所有 kind=sense/domain 的行都有词性；form_note 除外")
    return 0


# ---------------------------------------------------------------- CLI

def main() -> int:
    ap = argparse.ArgumentParser(description="ECDICT 释义 → 义项级词性（保守规则 + 兜底）")
    ap.add_argument("--input", help="ECDICT CSV 路径")
    ap.add_argument("--limit", type=int, default=0, help="只处理前 N 行")
    ap.add_argument("--json", action="store_true", help="输出 JSON 而不是报告")
    ap.add_argument("--self-test", action="store_true", help="用内置 fixture 跑断言")
    args = ap.parse_args()

    if args.self_test:
        return self_test()

    if not args.input:
        ap.error("需要 --input 或 --self-test")

    rows = read_rows(Path(args.input))
    if args.limit:
        rows = rows[: args.limit]
    results = [analyze_row(row) for row in rows]

    if args.json:
        print(json.dumps(results, ensure_ascii=False, indent=2, default=str))
    else:
        print_report(results)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
