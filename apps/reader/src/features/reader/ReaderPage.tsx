import { useReaderResources } from '../../hooks/useReaderResources';
import { articleOnlyPath, Link } from '../../router';
import { ReaderWorkspace } from './ReaderWorkspace';

interface ReaderPageProps {
  articleUid: string;
}

/**
 * Article + canvas + grammar start in parallel inside useReaderResources.
 * The reading shell (article, selection and L2 grammar) is always rendered
 * once the article is ready; the L1 canvas layer mounts when its data is.
 */
export function ReaderPage({ articleUid }: ReaderPageProps) {
  const resources = useReaderResources(articleUid);
  const { article, canvas, grammar } = resources;

  return (
    <div className="reader-page">
      <div className="reader-nav">
        <Link to="/reader/" className="back-link">
          <span aria-hidden="true">←</span> 返回文章列表
        </Link>
        <Link to={articleOnlyPath(articleUid)} className="back-link reader-nav__view-link">
          纯文章视图 <span aria-hidden="true">→</span>
        </Link>
      </div>

      {!article.data && article.status === 'loading' ? (
        <p className="page-status" role="status">
          正在加载文章、画布与语法标注…
        </p>
      ) : null}

      {!article.data && article.status === 'error' ? (
        <section className="state-panel state-panel--reader" role="alert" tabIndex={0}>
          <p className="eyebrow">无法打开阅读器</p>
          <h1>文章加载失败</h1>
          <p>{article.error ?? '无法加载文章，请稍后重试。'}</p>
          <button type="button" className="button button--primary" onClick={() => void resources.retryArticle()}>
            重试加载文章
          </button>
          <Link to="/reader/" className="button">
            返回文章列表
          </Link>
        </section>
      ) : null}

      {article.data ? (
        <>
          <header className="reader-header">
            <p className="eyebrow">READING CANVAS</p>
            <h1>{article.data.title}</h1>
            <div className="reader-meta">
              <span className="badge badge--level">
                等级 {article.data.level ?? '未分级'}
              </span>
              <span>词数 {article.data.word_count}</span>
              {article.data.author ? <span>作者 {article.data.author}</span> : null}
              <span>L1 本地标注 / L2 AI 语法</span>
            </div>
          </header>

          <ReaderWorkspace
            article={article.data}
            canvas={canvas}
            retryCanvas={resources.retryCanvas}
            grammar={grammar}
            parseState={resources.parseState}
            deletingId={resources.deletingId}
            deleteError={resources.deleteError}
            retryGrammar={resources.retryGrammar}
            requestParse={resources.requestParse}
            retryParse={resources.retryParse}
            clearParseError={resources.clearParseError}
            clearDeleteError={resources.clearDeleteError}
            deleteItem={resources.deleteItem}
          />
        </>
      ) : null}
    </div>
  );
}
