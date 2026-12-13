"""纯逻辑域层：抽词 / 映射 / 排期 / 编排 / 续航。

这一层不依赖数据库、不依赖时钟、不依赖网络，是 srs-service 里唯一能 100% 本地验证的部分，
也是评审时最该盯的地方 —— 算法错了，后面接口写对也没用。
"""

from app.domain import draw, mapping, ordering, schedule, streak  # noqa: F401

__all__ = ["draw", "mapping", "ordering", "schedule", "streak"]