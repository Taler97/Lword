"""请求/响应模型。只做形状校验，业务判断一律留在 service 层。

关于 ID：契约文档里写的是 `u_000001` / `w_00000042` 这种带前缀的字符串，
但库里的列是 bigint（docs/03）。这里两种都收，统一归一成 int 再往下传 ——
这样前端按契约传、内部按库用，不需要任何一方妥协。见 docs/08 D-9。
"""

from __future__ import annotations

from typing import Literal

from pydantic import BaseModel, Field

from app.domain.mapping import GRADE_TO_RATING, RATING_TO_GRADE
from app.errors import ERR_BAD_REQUEST, ApiError

SelfEval = Literal["unknown", "vague", "known"]
HintLevel = Literal["none", "l1", "l2", "l3"]
NotebookSource = Literal["srs", "reading", "manual"]

#: 契约允许 `u_123` / `w_123` / 纯数字 / 纯数字字符串
IdInput = int | str
#: 契约的 rating 是字符串；内部 FSRS 用 1..4 的整数。两种都收。
RatingInput = str | int

_ID_PREFIXES = ("u_", "w_")


def parse_id(value: IdInput, *, field: str = "id") -> int:
    """`u_7` / `w_00042` / `42` / `"42"` 一律归一成正整数。"""
    if isinstance(value, bool):  # bool 是 int 的子类，必须显式挡掉
        raise ApiError(ERR_BAD_REQUEST, f"{field} 非法：{value!r}")
    if isinstance(value, int):
        if value <= 0:
            raise ApiError(ERR_BAD_REQUEST, f"{field} 必须是正整数，实际 {value}")
        return value

    text = str(value).strip()
    for prefix in _ID_PREFIXES:
        if text.startswith(prefix):
            text = text[len(prefix):]
            break
    if not text.isdigit():
        raise ApiError(ERR_BAD_REQUEST, f"{field} 非法：{value!r}")
    number = int(text)
    if number <= 0:
        raise ApiError(ERR_BAD_REQUEST, f"{field} 必须是正整数，实际 {value}")
    return number


def word_ref(word_id: int) -> str:
    """对外只吐 `w_00000042`（docs/02 §0：bigint 不外露，前端不依赖具体宽度）。"""
    return f"w_{int(word_id):08d}"


def rating_of(value: RatingInput, *, field: str = "rating") -> str:
    """四档评分：字符串按契约原样收，整数 1..4 映射成字符串。"""
    if isinstance(value, str) and value in RATING_TO_GRADE:
        return value
    if isinstance(value, int) and not isinstance(value, bool) and value in GRADE_TO_RATING:
        return GRADE_TO_RATING[value]
    raise ApiError(ERR_BAD_REQUEST, f"{field} 非法：{value!r}，允许 {tuple(RATING_TO_GRADE)} 或 1..4")


class DrawRequest(BaseModel):
    book_id: IdInput | None = Field(default=None, description="不传则用当前词书")


class NewWordSubmitRequest(BaseModel):
    session_id: str = Field(description="GET /srs/session/new 返回的 session_uid")
    word_id: IdInput
    self_eval: SelfEval = Field(description="unknown=完全不认识，vague=模糊，known=认识")


class ReviewSubmitRequest(BaseModel):
    session_id: str = Field(description="GET /srs/session/review 返回的 session_uid")
    word_id: IdInput
    rating: RatingInput = Field(description="again/hard/good/easy，或 1..4")
    hint_level: HintLevel = "none"


class NotebookAddRequest(BaseModel):
    word_id: IdInput
    source: NotebookSource = "srs"


class BatchStatesRequest(BaseModel):
    user_id: IdInput
    word_ids: list[IdInput] = Field(min_length=1)


def clamp_page(page: int, page_size: int) -> tuple[int, int]:
    return max(1, page), min(200, max(1, page_size))