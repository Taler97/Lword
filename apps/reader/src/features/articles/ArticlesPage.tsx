import { useEffect, useState, type FormEvent } from 'react';
import { isAbortError } from '../../api';
import { useApi } from '../../hooks/useApi';
import { ReaderLink } from '../../router';
import type { ArticleListData, ArticleListItem } from '../../types';

type SortOrder = 'recommended' | 'newest';
type LoadStatus = 'loading' | 'ready' | 'error';
type ArticleLevel = 'easy' | 'moderate' | 'challenging' | 'hard';
type LevelFilter = ArticleLevel | '';

const PAGE_SIZE = 20;
const LEVEL_OPTIONS: readonly ArticleLevel[] = [
  'easy',
  'moderate',
  'challenging',
  'hard',
];

function isLevelFilter(value: string): value is LevelFilter {
  return value === '' || (LEVEL_OPTIONS as readonly string[]).includes(value);
}

function ArticleCard({ item }: { item: ArticleListItem }) {
  return (
    <ReaderLink
      articleUid={item.article_uid}
      aria-label={`打开文章：${item.title}`}
    >
      <article className="article-card">
        <div className="article-card__topline">
          <span className="article-card__eyebrow">READING</span>
          {item.has_canvas && <span className="badge badge--canvas">已画布</span>}
        </div>
        <h2 className="article-card__title">{item.title}</h2>
        <p className="article-card__byline">
          {item.author || '作者未署名'}
          {item.estimated_minutes ? ` · 约 ${item.estimated_minutes} 分钟` : ''}
        </p>
        <div className="article-card__meta">
          <span className="badge badge--level">等级 {item.level ?? '未分级'}</span>
          <span>词数 {item.word_count}</span>
          <span>可读性 {item.readability ?? '暂无'}</span>
        </div>
        <span className="article-card__cta" aria-hidden="true">
          开始阅读 <span>→</span>
        </span>
      </article>
    </ReaderLink>
  );
}

export function ArticlesPage() {
  const api = useApi();
  const [levelDraft, setLevelDraft] = useState<LevelFilter>('');
  const [level, setLevel] = useState<LevelFilter>('');
  const [sort, setSort] = useState<SortOrder>('recommended');
  const [page, setPage] = useState(1);
  const [data, setData] = useState<ArticleListData | null>(null);
  const [status, setStatus] = useState<LoadStatus>('loading');
  const [error, setError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    setStatus('loading');
    setError(null);
    const params = new URLSearchParams();
    params.set('page', String(page));
    params.set('page_size', String(PAGE_SIZE));
    params.set('sort', sort);
    if (level) params.set('level', level);

    api
      .get<ArticleListData>(`/read/articles?${params.toString()}`, { signal: controller.signal })
      .then((result) => {
        if (controller.signal.aborted) return;
        if (!result || !Array.isArray(result.items)) {
          throw new Error('文章列表响应格式有误。');
        }
        setData(result);
        setStatus('ready');
      })
      .catch((caught: unknown) => {
        if (controller.signal.aborted || isAbortError(caught)) return;
        setError(caught instanceof Error && caught.message ? caught.message : '无法加载文章列表，请稍后重试。');
        setStatus('error');
      });
    return () => controller.abort();
  }, [api, level, sort, page, reloadKey]);

  function applyFilter(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setPage(1);
    setLevel(levelDraft);
  }

  function clearFilter() {
    setLevelDraft('');
    setLevel('');
    setPage(1);
  }

  const pageSize = data?.page_size || PAGE_SIZE;
  const total = data?.total ?? 0;
  const totalPages = Math.max(1, Math.ceil(total / pageSize));
  const items = data?.items ?? [];

  return (
    <div className="page">
      <header className="page-heading">
        <div>
          <p className="eyebrow">LIBRARY</p>
          <h1>阅读文章</h1>
          <p className="page-heading__sub">
            先在真实原文里阅读并画标注；AI 语法拆分只在你明确点击后发生。
          </p>
        </div>
      </header>

      <form className="filters" onSubmit={applyFilter} aria-label="文章筛选">
        <div className="field field--inline">
          <label htmlFor="articles-level">等级筛选（可选）</label>
          <select
            id="articles-level"
            value={levelDraft}
            onChange={(event) => {
              if (isLevelFilter(event.target.value)) setLevelDraft(event.target.value);
            }}
          >
            <option value="">全部等级</option>
            {LEVEL_OPTIONS.map((option) => (
              <option key={option} value={option}>
                {option}
              </option>
            ))}
          </select>
        </div>
        <div className="field field--inline">
          <label htmlFor="articles-sort">排序</label>
          <select
            id="articles-sort"
            value={sort}
            onChange={(event) => {
              setSort(event.target.value as SortOrder);
              setPage(1);
            }}
          >
            <option value="recommended">推荐</option>
            <option value="newest">最新</option>
          </select>
        </div>
        <div className="filters__actions">
          <button type="submit" className="button button--secondary">
            筛选
          </button>
          {(level || levelDraft) && (
            <button type="button" className="button button--quiet" onClick={clearFilter}>
              清除筛选
            </button>
          )}
        </div>
      </form>

      {status === 'error' && (
        <section className="state-panel state-panel--error" role="alert" tabIndex={0}>
          <h2>文章列表加载失败</h2>
          <p>{error}</p>
          <button type="button" className="button button--primary" onClick={() => setReloadKey((value) => value + 1)}>
            重试
          </button>
        </section>
      )}

      {status === 'loading' && (
        <p className="page-status" role="status">
          正在加载文章列表…
        </p>
      )}

      {status === 'ready' && items.length === 0 && (
        <section className="state-panel" role="status">
          <h2>还没有可阅读的文章</h2>
          <p>{level ? `没有找到等级为「${level}」的文章，试试清除筛选。` : '当前没有可展示的文章。'}</p>
          {level && (
            <button type="button" className="button button--primary" onClick={clearFilter}>
              清除筛选
            </button>
          )}
        </section>
      )}

      {status === 'ready' && items.length > 0 && (
        <>
          <div className="articles-grid" aria-label="文章列表">
            {items.map((item) => (
              <ArticleCard key={item.article_uid} item={item} />
            ))}
          </div>
          <nav className="pagination" aria-label="文章分页">
            <button
              type="button"
              className="button button--quiet button--small"
              disabled={page <= 1}
              onClick={() => setPage((value) => Math.max(1, value - 1))}
            >
              ← 上一页
            </button>
            <span className="pagination__status" aria-live="polite">
              第 {page} / {totalPages} 页 · 共 {total} 篇
            </span>
            <button
              type="button"
              className="button button--quiet button--small"
              disabled={page >= totalPages}
              onClick={() => setPage((value) => value + 1)}
            >
              下一页 →
            </button>
          </nav>
        </>
      )}
    </div>
  );
}
