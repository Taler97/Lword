import { useEffect, useRef, useState } from 'react';
import { articlePath, Link } from '../../router';
import { ArticleBodyView } from '../reader/ArticleBodyView';
import { useArticleDetail } from './useArticleDetail';
import './ArticleReaderPage.css';

interface ArticleReaderPageProps {
  articleUid: string;
}

/**
 * A quiet, article-only reading surface. It deliberately has no grammar, canvas,
 * selection or lookup UI, so the reading column can be laid out on its own.
 */
export function ArticleReaderPage({ articleUid }: ArticleReaderPageProps) {
  const { status, article, error, retry } = useArticleDetail(articleUid);
  const bodyRef = useRef<HTMLDivElement | null>(null);
  const progress = useReadingProgress(status === 'ready' ? articleUid : null);

  const documentTitle = article?.title;
  useEffect(() => {
    if (!documentTitle) return;
    const previous = document.title;
    document.title = `${documentTitle} · 阅读画布`;
    return () => {
      document.title = previous;
    };
  }, [documentTitle]);

  const paragraphCount = article ? article.body.paragraphs.length : 0;
  const wordCount = article?.word_count ?? 0;
  const readingMinutes = Math.max(1, Math.ceil(wordCount / 200));
  const title = article?.title || '未命名文章';

  return (
    <div className="article-reader-view">
      <div
        className="article-reader-progress"
        role="progressbar"
        aria-label="全文阅读进度"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(progress * 100)}
      >
        <span style={{ transform: `scaleX(${progress})` }} />
      </div>

      <header className="article-reader-topbar">
        <div className="article-reader-topbar__inner">
          <Link to="/reader/" className="article-reader-brand" aria-label="阅读画布 · 返回文章列表">
            <span className="article-reader-brand__mark" aria-hidden="true">
              R
            </span>
            <span className="article-reader-brand__name">阅读画布</span>
            <span className="article-reader-brand__sub">Retain Reader</span>
          </Link>
          <nav className="article-reader-topbar__nav" aria-label="阅读视图">
            <Link
              to="/reader/"
              className="article-reader-topbar__link article-reader-topbar__link--list"
            >
              <span aria-hidden="true">←</span> 文章列表
            </Link>
            <Link
              to={articlePath(articleUid)}
              className="article-reader-topbar__link article-reader-topbar__link--switch"
            >
              完整阅读器 <span aria-hidden="true">↗</span>
            </Link>
          </nav>
        </div>
      </header>

      <div className="article-reader-content">
        {status === 'loading' && (
          <div className="article-reader-state article-reader-state--loading" role="status">
            <p className="article-reader-state__caption">Reading</p>
            <p className="article-reader-state__message">正在加载文章…</p>
          </div>
        )}

        {status === 'error' && (
          <section className="article-reader-state article-reader-state--error" role="alert">
            <p className="article-reader-state__caption">无法打开文章</p>
            <h1>文章没有加载出来</h1>
            <p className="article-reader-state__error">{error ?? '无法加载文章，请稍后重试。'}</p>
            <div className="article-reader-actions">
              <button type="button" className="article-reader-button" onClick={retry}>
                再试一次
              </button>
              <Link to="/reader/" className="article-reader-button article-reader-button--quiet">
                返回文章列表
              </Link>
            </div>
          </section>
        )}

        {status === 'ready' && article && (
          <article className="article-reader-article" aria-labelledby="article-reader-title">
            <header className="article-reader-article__header">
              <p className="article-reader-kicker">Reading note</p>
              <h1 id="article-reader-title">{title}</h1>
              <div className="article-reader-meta">
                <span className="article-reader-level">{article.level ?? '未分级'}</span>
                <span>{paragraphCount} 段</span>
                <span className="article-reader-meta__dot" aria-hidden="true" />
                <span>{wordCount} 词</span>
                <span className="article-reader-meta__dot" aria-hidden="true" />
                <span>约 {readingMinutes} 分钟</span>
                {article.author ? (
                  <span className="article-reader-byline">{article.author}</span>
                ) : null}
              </div>
            </header>

            <div className="article-reader-body">
              <ArticleBodyView
                body={article.body}
                rootRef={bodyRef}
                className="article-reader-body__text"
              />
            </div>

            <footer className="article-reader-end">
              <span className="article-reader-end__mark" aria-label="文章结束">
                END · RETAIN READER
              </span>
              <Link to="/reader/" className="article-reader-end__link">
                返回文章列表 <span aria-hidden="true">→</span>
              </Link>
            </footer>
          </article>
        )}
      </div>
    </div>
  );
}

/** A thin reading-progress line driven by document scroll, with no layout dependence. */
function useReadingProgress(revision: string | null): number {
  const [progress, setProgress] = useState(0);

  useEffect(() => {
    let frame = 0;

    const measure = () => {
      frame = 0;
      const root = document.documentElement;
      const scrollable = root.scrollHeight - window.innerHeight;
      const next = scrollable > 0 ? Math.min(1, Math.max(0, window.scrollY / scrollable)) : 0;
      setProgress((previous) => (Math.abs(previous - next) < 0.0005 ? previous : next));
    };
    const schedule = () => {
      if (frame === 0) frame = window.requestAnimationFrame(measure);
    };

    measure();
    window.addEventListener('scroll', schedule, { passive: true });
    window.addEventListener('resize', schedule);
    const observer =
      typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(schedule);
    observer?.observe(document.body);

    return () => {
      window.removeEventListener('scroll', schedule);
      window.removeEventListener('resize', schedule);
      observer?.disconnect();
      if (frame !== 0) window.cancelAnimationFrame(frame);
    };
  }, [revision]);

  return progress;
}
