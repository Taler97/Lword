"""测试前置：必须在 import app.* 之前把环境变量放好（Settings 是 lru_cache 的）。"""

from __future__ import annotations

import os

os.environ.setdefault("SRS_INSECURE_DEV_AUTH", "true")
os.environ.setdefault("SRS_DEFAULT_TZ", "Asia/Shanghai")
os.environ.setdefault("SRS_DATABASE_URL", "postgresql://nobody@127.0.0.1:1/none")
os.environ.setdefault("SRS_LOG_LEVEL", "warning")