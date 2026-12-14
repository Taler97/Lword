#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Build v2 morphemes / word_roots from the BAWF morphology database.

Source:
- BAWF_FINAL.csv.gz (British and American Word Families Project)
- https://cgg-projects.github.io/BAWF_V1/
- Columns used: Word, GPT_Root, Greek_Latin_Root_1/2,
  Greek_Latin_Meaning_1/2, Prefix_1..3, Suffix_1..6.

Decision:
- Only words already in v2 words.csv (entry_type='word').
- Main root: prefer a Greek/Latin root variant (length >= 3) that occurs in the
  word; else GPT_Root when it differs from the word itself.
- Whole-word GPT roots (care, pizza, slay) are not treated as a "root";
  they stay root_status='failed'.
- Prefixes/suffixes come from BAWF columns; root_segments is stored only when
  prefixes + root + suffixes exactly reconstruct the lemma.
- root_confidence: 0.85 for Greek/Latin root, 0.80 for GPT root.
- No LLM generation at load time; BAWF is an AI-informed source, meanings are
  kept when BAWF provides them; common affix meanings are curated.
"""
from __future__ import annotations

import argparse
import csv
import gzip
import json
from collections import Counter
from pathlib import Path

MEANINGS = {
    ("prefix", "un"): "不；相反",
    ("prefix", "re"): "再；回",
    ("prefix", "in"): "不；进入",
    ("prefix", "im"): "不；进入",
    ("prefix", "il"): "不",
    ("prefix", "ir"): "不",
    ("prefix", "dis"): "不；分离",
    ("prefix", "pre"): "前；预先",
    ("prefix", "post"): "后",
    ("prefix", "sub"): "下；次",
    ("prefix", "super"): "上；超",
    ("prefix", "inter"): "之间；相互",
    ("prefix", "trans"): "横跨；转变",
    ("prefix", "ex"): "出；前任",
    ("prefix", "de"): "向下；去除",
    ("prefix", "pro"): "向前；支持",
    ("prefix", "anti"): "反对；抗",
    ("prefix", "auto"): "自己；自动",
    ("prefix", "bi"): "二；双",
    ("prefix", "tri"): "三",
    ("prefix", "multi"): "多",
    ("prefix", "mono"): "单；一",
    ("prefix", "micro"): "小；微",
    ("prefix", "macro"): "大；宏",
    ("prefix", "tele"): "远",
    ("prefix", "bio"): "生命",
    ("prefix", "geo"): "地球；土地",
    ("prefix", "hydro"): "水",
    ("prefix", "therm"): "热",
    ("prefix", "chron"): "时间",
    ("prefix", "phon"): "声音",
    ("prefix", "graph"): "写；画",
    ("prefix", "photo"): "光",
    ("prefix", "psych"): "心理；精神",
    ("prefix", "circum"): "环绕",
    ("prefix", "con"): "共同；一起",
    ("prefix", "com"): "共同；一起",
    ("prefix", "ad"): "向；靠近",
    ("prefix", "ab"): "离开",
    ("prefix", "ob"): "反对；朝向",
    ("prefix", "mal"): "坏；不良",
    ("prefix", "bene"): "好；善",
    ("prefix", "mis"): "错误；坏",
    ("prefix", "non"): "非；不",
    ("prefix", "over"): "过度；在上",
    ("prefix", "under"): "不足；在下",
    ("prefix", "semi"): "半",
    ("prefix", "hemi"): "半",
    ("prefix", "poly"): "多",
    ("prefix", "hyper"): "过度；超",
    ("prefix", "hypo"): "不足；下",
    ("suffix", "tion"): "名词后缀：动作/状态",
    ("suffix", "sion"): "名词后缀：动作/状态",
    ("suffix", "ment"): "名词后缀：行为/结果",
    ("suffix", "ness"): "名词后缀：性质/状态",
    ("suffix", "ity"): "名词后缀：性质/状态",
    ("suffix", "able"): "形容词后缀：可……的",
    ("suffix", "ible"): "形容词后缀：可……的",
    ("suffix", "al"): "形容词/名词后缀",
    ("suffix", "ic"): "形容词后缀：……的",
    ("suffix", "ous"): "形容词后缀：多……的",
    ("suffix", "ful"): "形容词后缀：充满……的",
    ("suffix", "less"): "形容词后缀：没有……的",
    ("suffix", "ly"): "副词后缀",
    ("suffix", "ize"): "动词后缀：使……化",
    ("suffix", "ise"): "动词后缀：使……化",
    ("suffix", "ify"): "动词后缀：使……",
    ("suffix", "er"): "名词后缀：人/物",
    ("suffix", "or"): "名词后缀：人/物",
    ("suffix", "ist"): "名词后缀：人",
    ("suffix", "ism"): "名词后缀：主义/学说",
    ("suffix", "ance"): "名词后缀：状态/行为",
    ("suffix", "ence"): "名词后缀：状态/行为",
    ("suffix", "ant"): "名词/形容词后缀：人/……的",
    ("suffix", "ent"): "名词/形容词后缀：人/……的",
    ("suffix", "age"): "名词后缀：状态/集合",
    ("suffix", "ship"): "名词后缀：关系/状态",
    ("suffix", "hood"): "名词后缀：身份/时期",
    ("suffix", "ward"): "方向后缀",
    ("suffix", "wise"): "方式后缀",
    ("suffix", "ary"): "形容词/名词后缀：与……有关",
    ("suffix", "ory"): "形容词/名词后缀：与……有关",
    ("suffix", "ive"): "形容词后缀：有……性质",
    ("suffix", "ative"): "形容词后缀：有……性质",
    ("suffix", "en"): "动词/形容词后缀：使……",
    ("suffix", "fy"): "动词后缀：使……",
    ("root", "duc"): "引导；带领",
    ("root", "duct"): "引导；带领",
    ("root", "spect"): "看",
    ("root", "scrib"): "写",
    ("root", "script"): "写",
    ("root", "port"): "携带；运",
    ("root", "cred"): "相信",
    ("root", "ject"): "投掷",
    ("root", "mit"): "送；放出",
    ("root", "miss"): "送；放出",
    ("root", "fac"): "做；制造",
    ("root", "fect"): "做；制造",
    ("root", "form"): "形状",
    ("root", "struct"): "建造",
    ("root", "tract"): "拉；拖",
    ("root", "vert"): "转",
    ("root", "vers"): "转",
    ("root", "voc"): "声音；叫",
    ("root", "chron"): "时间",
    ("root", "geo"): "地球；土地",
    ("root", "therm"): "热",
    ("root", "hydro"): "水",
    ("root", "phon"): "声音",
    ("root", "graph"): "写；画",
    ("root", "photo"): "光",
    ("root", "bio"): "生命",
    ("root", "psych"): "心理；精神",
    ("root", "log"): "言语；学科",
    ("root", "meter"): "测量",
    ("root", "morph"): "形状",
    ("root", "path"): "感情；疾病",
    ("root", "phil"): "爱",
    ("root", "soph"): "智慧",
    ("root", "tele"): "远",
    ("root", "aud"): "听",
    ("root", "vis"): "看",
    ("root", "vid"): "看",
    ("root", "dict"): "说",
    ("root", "man"): "手",
    ("root", "ped"): "脚；儿童",
    ("root", "pod"): "脚",
    ("root", "cap"): "拿；抓",
    ("root", "cept"): "拿；抓",
    ("root", "ten"): "握；持",
    ("root", "tain"): "握；持",
    ("root", "mov"): "动",
    ("root", "mot"): "动",
    ("root", "ced"): "走；让步",
    ("root", "cess"): "走；让步",
    ("root", "flu"): "流",
    ("root", "grad"): "步；走",
    ("root", "gress"): "步；走",
    ("root", "rupt"): "破",
    ("root", "fract"): "破",
    ("root", "frag"): "破",
    ("root", "sect"): "切",
    ("root", "cis"): "切",
    ("root", "tort"): "扭",
    ("root", "plic"): "折",
    ("root", "pend"): "挂；称",
    ("root", "pens"): "挂；称",
    ("root", "pos"): "放",
    ("root", "pon"): "放",
    ("root", "stat"): "站",
    ("root", "sid"): "坐",
    ("root", "serv"): "服务；保持",
    ("root", "sent"): "感觉",
    ("root", "sens"): "感觉",
    ("root", "spir"): "呼吸",
    ("root", "temp"): "时间",
    ("root", "terr"): "土地",
    ("root", "vac"): "空",
    ("root", "ven"): "来",
    ("root", "vent"): "来",
    ("root", "viv"): "生命",
    ("root", "vit"): "生命",
    ("root", "fer"): "带来；承受",
    ("root", "luc"): "光",
    ("root", "lum"): "光",
    ("root", "mar"): "海",
    ("root", "nav"): "船",
    ("root", "reg"): "统治；规则",
    ("root", "pop"): "人民",
    ("root", "urb"): "城市",
    ("root", "civ"): "公民",
    ("root", "jur"): "法；宣誓",
    ("root", "jud"): "判断",
    ("root", "fid"): "相信",
    ("root", "sci"): "知道",
    ("root", "num"): "数",
    ("root", "equ"): "相等",
    ("root", "simil"): "相似",
    ("root", "magn"): "大",
    ("root", "min"): "小",
    ("root", "mult"): "多",
    ("root", "uni"): "一",
}


def clean_piece(value: str) -> str:
    return (value or "").strip().strip("-").replace(" ", "")


def variants(value: str) -> list[str]:
    return [clean_piece(x) for x in (value or "").split("_") if clean_piece(x)]


def choose_root(row: dict, lemma: str) -> tuple[str, str, str]:
    """Return (root, source_kind, meaning_en)."""
    for col, meaning_col in (
        ("Greek_Latin_Root_1", "Greek_Latin_Meaning_1"),
        ("Greek_Latin_Root_2", "Greek_Latin_Meaning_2"),
    ):
        vs = [v for v in variants(row.get(col, "")) if len(v) >= 3 and v in lemma]
        if vs:
            root = max(vs, key=len)
            return root, "greek_latin", (row.get(meaning_col) or "").strip()
    gpt = clean_piece(row.get("GPT_Root", ""))
    if gpt and gpt != lemma and len(gpt) >= 2:
        return gpt, "gpt", ""
    return "", "", ""


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--bawf", default="/tmp/BAWF_FINAL.csv.gz")
    ap.add_argument("--words", default="/tmp/v2load/words.csv")
    ap.add_argument("--out", default="/tmp/rootsload")
    args = ap.parse_args()

    outdir = Path(args.out)
    outdir.mkdir(parents=True, exist_ok=True)

    words = {}
    with Path(args.words).open(encoding="utf-8", newline="") as f:
        for row in csv.DictReader(f):
            words[row["lemma"].lower()] = row
    selected = {}

    with gzip.open(args.bawf, "rt", encoding="utf-8", errors="replace", newline="") as f:
        for row in csv.DictReader(f):
            word = (row.get("Word") or "").lower().strip()
            if word in words and word not in selected:
                selected[word] = row

    morphs = {}

    def add_morph(kind: str, text: str, meaning_en: str = "", origin: str = ""):
        text = clean_piece(text)
        if not text:
            return
        key = (kind, text)
        if key in morphs:
            if meaning_en and not morphs[key]["meaning_en"]:
                morphs[key]["meaning_en"] = meaning_en
            return
        morphs[key] = {
            "kind": kind,
            "text": text,
            "meaning_zh": MEANINGS.get(key, ""),
            "meaning_en": (meaning_en or "").replace("_", "; ").strip(),
            "origin": origin,
        }

    rows = []
    stats = Counter()
    for lemma, row in selected.items():
        info = words[lemma]
        if info["entry_type"] != "word":
            stats["skipped_nonstandard"] += 1
            continue
        root, root_source, root_meaning = choose_root(row, lemma)
        prefixes = []
        for i in range(1, 4):
            p = clean_piece(row.get(f"Prefix_{i}", ""))
            if p:
                prefixes.append(p)
        suffixes = []
        for i in range(1, 7):
            s = clean_piece(row.get(f"Suffix_{i}", ""))
            if s:
                suffixes.append(s)

        if not root:
            rows.append({
                "word_uid": info["word_uid"],
                "status": "failed",
                "root_text": "",
                "root_segments": "",
                "root_confidence": "",
            })
            stats["failed"] += 1
            continue

        add_morph("root", root, root_meaning, root_source)
        for p in prefixes:
            add_morph("prefix", p)
        for s in suffixes:
            add_morph("suffix", s)

        segments = prefixes + [root] + suffixes
        segments_ok = "".join(segments).lower() == lemma
        confidence = 0.85 if root_source == "greek_latin" else 0.80
        if not segments_ok:
            confidence = 0.70
        rows.append({
            "word_uid": info["word_uid"],
            "status": "done",
            "root_text": root,
            "root_segments": json.dumps(segments, ensure_ascii=False) if segments_ok else "",
            "root_confidence": f"{confidence:.2f}",
        })
        stats["done"] += 1
        stats["root_" + root_source] += 1
        if segments_ok:
            stats["segments_ok"] += 1
        else:
            stats["segments_fallback"] += 1

    # stable IDs, duplicate text/kind gets homograph_no
    items = sorted(morphs.values(), key=lambda m: (m["kind"], m["text"]))
    seen = Counter()
    for m in items:
        seen[(m["kind"], m["text"])] += 1
        m["homograph_no"] = seen[(m["kind"], m["text"])]
    for i, m in enumerate(items, 1):
        m["morpheme_uid"] = f"m_{i:06d}"

    with (outdir / "morphemes.csv").open("w", encoding="utf-8", newline="") as f:
        w = csv.writer(f, lineterminator="\n")
        w.writerow([
            "morpheme_uid", "text", "kind", "homograph_no", "meaning_zh",
            "meaning_en", "origin", "etymology", "allomorphs", "free_word_uid", "source",
        ])
        for m in items:
            w.writerow([
                m["morpheme_uid"], m["text"], m["kind"], m["homograph_no"],
                m["meaning_zh"], m["meaning_en"], m["origin"], "", "[]",
                words.get(m["text"], {}).get("word_uid", ""), "bawf",
            ])

    with (outdir / "word_roots.csv").open("w", encoding="utf-8", newline="") as f:
        w = csv.DictWriter(
            f, fieldnames=["word_uid", "status", "root_text", "root_segments", "root_confidence"],
            lineterminator="\n",
        )
        w.writeheader()
        w.writerows(rows)

    stats["words"] = len(words)
    stats["selected_bawf"] = len(selected)
    stats["morphemes"] = len(items)
    stats["root_words"] = sum(1 for r in rows if r["status"] == "done")
    stats["failed_words"] = sum(1 for r in rows if r["status"] == "failed")
    (outdir / "roots_stats.json").write_text(
        json.dumps(stats, ensure_ascii=False, indent=2), encoding="utf-8"
    )
    print(json.dumps(stats, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
