"""统一错误：HTTP 状态 + 业务码（docs/02 §0.2：1xxxx 参数 / 2xxxx 鉴权 / 4xxxx 不存在 / 5xxxx 冲突 / 9xxxx 内部）。"""

from __future__ import annotations

ERR_BAD_REQUEST = 10001
ERR_UNAUTHORIZED = 20001
ERR_TOKEN_EXPIRED = 20002
ERR_FORBIDDEN = 30001
ERR_NOT_FOUND = 40002
ERR_CONFLICT = 50001
ERR_INTERNAL = 90001


class ApiError(Exception):
    def __init__(self, code: int, message: str, http_status: int = 400):
        super().__init__(message)
        self.code = code
        self.message = message
        self.http_status = http_status
