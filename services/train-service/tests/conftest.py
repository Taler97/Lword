"""测试夹具：不连库、不起真服务，只把 env 钉住。"""

from __future__ import annotations

import os
import sys
from pathlib import Path

SERVICE_DIR = Path(__file__).resolve().parents[1]
if str(SERVICE_DIR) not in sys.path:
    sys.path.insert(0, str(SERVICE_DIR))

os.environ.setdefault("TRAIN_LOG_LEVEL", "warning")
# 路由单测默认不发 service token；test_auth.py 单独打开校验。
os.environ.setdefault("TRAIN_AUTH_DISABLED", "1")
# API 用例固定走内存实现：不因本机碰巧设了 TRAIN_DATABASE_URL 就让 STORE 变成连库版
# （test_store_db.py 需要真库时会在自己的 fixture 里再设回来并直接用 DbParamStore）。
os.environ.pop("TRAIN_DATABASE_URL", None)
