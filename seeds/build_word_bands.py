# -*- coding: utf-8 -*-
"""按真实词频重算 svc_word.words.freq_band，输出幂等 SQL。

口径来自 docs/core/00-PRD.md 3.2：高频 = 前 50%，中频 = 50%–85%，低频 = 85%–100%。
**词集不变**，只改 freq_band —— 不动 word_uid、inflections 和已有学习记录。

排序键取自 ECDICT 的 bnc 排名（数字越小越常用）：
  bnc 有值用 bnc；否则 50000 + frq；都没有排最后。

用法（仓库根目录）：

  # 1. 从库里导出权威词表（6000 个 lemma，一行一个）
  psql -At -c "select lemma from words order by lemma" > /tmp/lemmas.txt

  # 2. 生成 SQL
  python seeds/build_word_bands.py --ecdict /path/to/ecdict.csv --lemmas /tmp/lemmas.txt

  # 3. 用服务角色执行（幂等，可重复跑）
  psql -U svc_word -d svc_word -v ON_ERROR_STOP=1 -f seeds/02_word_freq_band.sql

ECDICT: https://github.com/skywind3000/ECDICT （MIT）
"""
import argparse
import csv
import sys

PERCENT_HIGH = 0.50   # 前 50% → 高频
PERCENT_MID = 0.85    # 50%–85% → 中频，其余 → 低频


def rank_of(row):
    bnc = (row.get('bnc') or '').strip()
    frq = (row.get('frq') or '').strip()
    if bnc.isdigit() and int(bnc) > 0:
        return int(bnc)
    if frq.isdigit() and int(frq) > 0:
        return 50000 + int(frq)
    return 999999


def load_ranks(path):
    ranks = {}
    with open(path, encoding='utf-8-sig', newline='') as f:
        for row in csv.DictReader(f):
            w = (row.get('word') or '').strip()
            if w and w not in ranks:
                ranks[w] = rank_of(row)
    return ranks


def load_lemmas(path):
    with open(path, encoding='utf-8-sig') as f:
        return [ln.strip() for ln in f if ln.strip()]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--ecdict', required=True, help='ECDICT 的 ecdict.csv 路径')
    ap.add_argument('--lemmas', required=True, help='词表文件：一行一个 lemma')
    ap.add_argument('--out', default='seeds/02_word_freq_band.sql')
    args = ap.parse_args()

    ranks = load_ranks(args.ecdict)
    lemmas = load_lemmas(args.lemmas)
    if not lemmas:
        sys.exit('词表为空')

    missing = [w for w in lemmas if w not in ranks]
    items = sorted(((ranks[w], w) for w in lemmas if w in ranks), key=lambda x: (x[0], x[1]))

    n = len(items)
    cut_high = int(round(n * PERCENT_HIGH))
    cut_mid = int(round(n * PERCENT_MID))

    rows = []
    for i, (rank, w) in enumerate(items):
        band = 1 if i < cut_high else (2 if i < cut_mid else 3)
        rows.append((w, band))

    cnt = {1: 0, 2: 0, 3: 0}
    rng = {}
    for i, (rank, _w) in enumerate(items):
        band = 1 if i < cut_high else (2 if i < cut_mid else 3)
        cnt[band] += 1
        lo, hi = rng.get(band, (rank, rank))
        rng[band] = (min(lo, rank), max(hi, rank))

    print(f'词表 {len(lemmas)} 个，命中 ECDICT 排名 {n} 个，缺失 {len(missing)} 个')
    for band in (1, 2, 3):
        lo, hi = rng[band]
        print(f'  band{band}: {cnt[band]:5d} 词   排名 {lo}..{hi}')
    if missing:
        print('  缺失（会保留原 band、不写入 SQL）：' + ', '.join(missing[:20])
              + (' ...' if len(missing) > 20 else ''))

    lines = []
    lines.append('-- 自动生成，请勿手改：python seeds/build_word_bands.py --ecdict ... --lemmas ...')
    lines.append('-- 口径：docs/core/00-PRD.md 3.2 —— 高频前 50% / 中频 50-85% / 低频 85-100%')
    lines.append(f'-- 词集 {n} 词：band1 {cnt[1]} / band2 {cnt[2]} / band3 {cnt[3]}')
    for band in (1, 2, 3):
        lo, hi = rng[band]
        lines.append(f'--   band{band} 排名区间 {lo}..{hi}')
    lines.append('--')
    lines.append('-- 幂等：只把与目标值不同的行改掉，重复执行结果不变。')
    lines.append('-- 不改词集，因此 word_uid / word_inflections / 学习记录都不受影响。')
    lines.append('')
    lines.append('BEGIN;')
    lines.append('')
    lines.append('CREATE TEMP TABLE _reband (')
    lines.append('    lemma     text    PRIMARY KEY,')
    lines.append('    freq_band smallint NOT NULL CHECK (freq_band IN (1, 2, 3))')
    lines.append(') ON COMMIT DROP;')
    lines.append('')
    lines.append('INSERT INTO _reband (lemma, freq_band) VALUES')
    body = []
    for w, band in rows:
        body.append("    ('%s', %d)" % (w.replace("'", "''"), band))
    lines.append(',\n'.join(body) + ';')
    lines.append('')
    lines.append('UPDATE words w')
    lines.append('   SET freq_band = r.freq_band')
    lines.append('  FROM _reband r')
    lines.append(' WHERE r.lemma = w.lemma')
    lines.append('   AND w.freq_band IS DISTINCT FROM r.freq_band;')
    lines.append('')
    lines.append('DO $$')
    lines.append('DECLARE')
    lines.append('    missing int;')
    lines.append('    bad     int;')
    lines.append('BEGIN')
    lines.append('    SELECT count(*) INTO missing')
    lines.append('      FROM _reband r')
    lines.append('      LEFT JOIN words w ON w.lemma = r.lemma')
    lines.append('     WHERE w.lemma IS NULL;')
    lines.append("    IF missing > 0 THEN")
    lines.append("        RAISE EXCEPTION '有 % 个词不在 words 表里，先补词表再跑', missing;")
    lines.append('    END IF;')
    lines.append('')
    lines.append('    SELECT count(*) INTO bad FROM words WHERE freq_band NOT IN (1, 2, 3);')
    lines.append("    IF bad > 0 THEN")
    lines.append("        RAISE EXCEPTION '有 % 行 freq_band 越界', bad;")
    lines.append('    END IF;')
    lines.append('END $$;')
    lines.append('')
    lines.append('COMMIT;')
    lines.append('')
    lines.append('-- 核对结果')
    lines.append('SELECT freq_band,')
    lines.append('       count(*) AS n,')
    lines.append('       round(100.0 * count(*) / sum(count(*)) OVER (), 2) AS pct')
    lines.append('  FROM words')
    lines.append(' GROUP BY freq_band')
    lines.append(' ORDER BY freq_band;')

    with open(args.out, 'w', encoding='utf-8', newline='\n') as f:
        f.write('\n'.join(lines) + '\n')
    print('已写出 ' + args.out)


if __name__ == '__main__':
    main()