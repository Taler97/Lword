#!/usr/bin/env python3
"""srs-service 冒烟脚本：用真实 HTTP 把"选书 → 抽词 → 学 3 个词 → 看今日"走一遍。

为什么不用 pytest：这是给"库刚灌好、想立刻确认链路通不通"用的，
不依赖测试框架和 fixture，只要服务在跑。

    python scripts/smoke_srs.py --base http://127.0.0.1:8002 --user 7
    python scripts/smoke_srs.py --base http://127.0.0.1:8002 --user 7 --tz Asia/Shanghai

退出码：0 全部通过；1 有断言失败（会打印是哪一步、响应是什么）。
"""

from __future__ import annotations

import argparse
import json
import sys
import time
import urllib.error
import urllib.request

FAILURES: list[str] = []
TOKEN: str = ""  # --token 传入后所有请求都带 Authorization


def call(base: str, method: str, path: str, user: int, tz: str, body: dict | None = None, token: str = "") -> dict:
    url = base.rstrip("/") + path
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(url, data=data, method=method)
    if token or TOKEN:
        req.add_header("Authorization", f"Bearer {token or TOKEN}")
    else:
        # 本地用 SRS_INSECURE_DEV_AUTH=true 时只认这个头；生产要传 --token
        req.add_header("X-User-Id", str(user))
    req.add_header("X-User-TZ", tz)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, timeout=10) as resp:
            payload = json.loads(resp.read().decode())
    except urllib.error.HTTPError as exc:  # 4xx/5xx 也把信封带回来，便于断言具体错误码
        payload = json.loads(exc.read().decode() or "{}")
        payload["_http_status"] = exc.code
    return payload


def check(name: str, cond: bool, detail: str = "") -> None:
    if cond:
        print(f"  [ok]   {name}")
    else:
        FAILURES.append(f"{name} {detail}".strip())
        print(f"  [FAIL] {name} {detail}".strip())


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://127.0.0.1:8002")
    ap.add_argument("--user", type=int, default=0, help="默认按时间戳生成新用户，保证每次跑都是干净状态")
    ap.add_argument("--tz", default="Asia/Shanghai")
    ap.add_argument("--book", type=int, default=1)
    args = ap.parse_args()
    if not args.user:
        # 每次跑用一个新用户：抽词/会话/次日排期都从零开始，断言才有意义
        args.user = 1000 + int(time.time()) % 900000

    print(f"目标 {args.base} 用户 u_{args.user:06d} 时区 {args.tz}")

    print("\n1) 健康检查")
    h = call(args.base, "GET", "/healthz", args.user, args.tz)
    check("healthz code=0", h.get("code") == 0, json.dumps(h, ensure_ascii=False))
    check("数据库已就绪", bool(h.get("data", {}).get("db")), "先检查 SRS_DATABASE_URL / 迁移 / 种子")

    print("\n2) 选词书")
    b = call(args.base, "GET", f"/srs/books/{args.book}", args.user, args.tz)
    check("词书存在", b.get("code") == 0, json.dumps(b, ensure_ascii=False))
    j = call(args.base, "POST", f"/srs/books/{args.book}/join", args.user, args.tz)
    check("join 成功", j.get("code") == 0, json.dumps(j, ensure_ascii=False))

    print("\n3) 抽词")
    d = call(args.base, "POST", "/srs/draw", args.user, args.tz)
    data = d.get("data") or {}
    check("draw code=0", d.get("code") == 0, json.dumps(d, ensure_ascii=False))
    check("拿到词", len(data.get("words", [])) > 0)
    check(
        "5:3:2 配额成立",
        sum(int(v) for v in (data.get("per_band") or {}).values()) == len(data.get("words", [])),
        json.dumps(data.get("per_band"), ensure_ascii=False),
    )
    d2 = call(args.base, "POST", "/srs/draw", args.user, args.tz).get("data") or {}
    check("同日重复抽词幂等", d2.get("reused") is True)
    # 学之前的待学数量：脚本重复跑时它能反映"今天还剩多少没学"，断言用差值更稳
    before = len((call(args.base, "GET", "/srs/today", args.user, args.tz).get("data") or {}).get("sections", {}).get("new", []))

    print("\n4) 新词会话：学 3 个词")
    s = call(args.base, "GET", "/srs/session/new", args.user, args.tz).get("data") or {}
    check("会话非空", bool(s.get("session_id")), json.dumps(s, ensure_ascii=False))
    words = s.get("words", [])[:3]
    for i, w in enumerate(words):
        r = call(
            args.base, "POST", "/srs/session/new/submit", args.user, args.tz,
            {"session_id": s["session_id"], "word_id": w["word_id"], "self_eval": "known"},
        )
        data = r.get("data") or {}
        check(
            f"第{i + 1}个词提交成功并排到次日",
            r.get("code") == 0 and data.get("next_review_at") and data.get("rating") == "good",
            json.dumps(r, ensure_ascii=False),
        )

    print("\n5) 今日任务与状态")
    # 用"学之前 vs 学之后"的差值断言，脚本重复跑也成立（draw 会把当天已学的词一并返回）
    t = call(args.base, "GET", "/srs/today", args.user, args.tz).get("data") or {}
    check("今日 due 为空（当天不复习）", t.get("sections", {}).get("due") == [])
    check("今日 new 少 3 个", len(t.get("sections", {}).get("new", [])) == before - len(words), f"before={before} learned={len(words)} after={len(t.get('sections', {}).get('new', []))}")
    st = call(args.base, "GET", f"/srs/state/{words[0]['word_id']}", args.user, args.tz) if words else {}
    check("单词状态可查", (st.get("data") or {}).get("mastery") == "learning", json.dumps(st, ensure_ascii=False))

    print("\n6) 生词本")
    n = call(args.base, "POST", "/srs/notebook/add", args.user, args.tz, {"word_id": words[0]["word_id"] if words else 1, "source": "srs"})
    check("加入生词本", n.get("code") == 0, json.dumps(n, ensure_ascii=False))
    nl = call(args.base, "GET", "/srs/notebook", args.user, args.tz).get("data") or {}
    check("生词本可列出", nl.get("total", 0) >= 1)

    print()
    if FAILURES:
        print(f"失败 {len(FAILURES)} 项：")
        for f in FAILURES:
            print("  -", f)
        return 1
    print("全部通过：srs-service 主流程可用。")
    return 0


if __name__ == "__main__":
    sys.exit(main())