-- ============================================================
-- FSRS 通用冷参数（P0 唯一的一套）
-- 目标库：svc_train（由 svc_train 角色执行）
-- 幂等：version = 1 已存在则跳过，可重复执行
-- 换参数集 = 插入 version + 1 的新行，不覆盖旧行（保留 enabled_at 历史）
-- 依据：open-spaced-repetition/py-fsrs DEFAULT_PARAMETERS（FSRS-6，21 个权重）
-- 详见 docs/core/06-fsrs.md
-- ============================================================

BEGIN;

INSERT INTO public.fsrs_params_universal (param_set, version, enabled_at)
SELECT
  $json$
  {
    "algorithm": "FSRS-6",
    "weights": [
      0.212, 1.2931, 2.3065, 8.2956, 6.4133, 0.8334, 3.0194, 0.001, 1.8722,
      0.1666, 0.796, 1.4835, 0.0614, 0.2629, 1.6483, 0.6014, 1.8729, 0.5425,
      0.0912, 0.0658, 0.1542
    ],
    "desired_retention": 0.9,
    "maximum_interval": 36500,
    "enable_fuzzing": false,
    "no_same_day_review": true,
    "source": "open-spaced-repetition/py-fsrs DEFAULT_PARAMETERS",
    "notes": "FSRS-6 通用默认权重，未经用户数据训练。enable_fuzzing=false 保证契约测试可复现；no_same_day_review=true 对应产品决策『首评次日起复习』，w17/w18/w19 仅在间隔 < 1 天时生效，本产品不触发。"
  }
  $json$::jsonb,
  1,
  now()
WHERE NOT EXISTS (
  SELECT 1 FROM public.fsrs_params_universal WHERE version = 1
);

COMMIT;

-- 自检：应返回恰好 1 行，weights 长度 21
-- SELECT version, param_set->>'algorithm' AS algo,
--        jsonb_array_length(param_set->'weights') AS weight_count,
--        param_set->>'desired_retention' AS retention
--   FROM fsrs_params_universal WHERE version = 1;
