import { useRef } from 'react';
import { useReaderResources } from '../../hooks/useReaderResources';
import { Link } from '../../router';
import { ArticleBodyView } from './ArticleBodyView';
import { ReaderWorkspace } from './ReaderWorkspace';

interface ReaderPageProps {
  articleUid: string;
}

/**
 * Article + canvas + grammar start in parallel inside useReaderResources.
 * A grammar failure is confined to the grammar panel; the article and L1
 * editor remain mounted and interactive.
 */
export function ReaderPage({ articleUid }: ReaderPageProps) {
  const resources = useReaderResources(articleUid);
  const { article, canvas, grammar } = resources;
  const previewRootRef = useRef<HTMLDivElement>(null);

  return (
    <div className="reader-page">
      <div className="reader-nav">
        <Link to="/reader/" className="back-link">
          <span aria-hidden="true">←</span> 返回文章列表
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

          {canvas.data ? (
            <ReaderWorkspace
              article={article.data}
              initialCanvas={canvas.data}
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
          ) : (
            <div className="reader-layout">
              <div className="reader-main">
                {canvas.status === 'error' ? (
                  <div className="notice notice--error" role="alert" tabIndex={0}>
                    <p>画布加载失败：{canvas.error ?? '无法加载用户标注，请稍后重试。'}</p>
                    <div className="notice__actions">
                      <button
                        type="button"
                        className="button"
                        onClick={() => void resources.retryCanvas()}
                      >
                        重试加载画布
                      </button>
                    </div>
                  </div>
                ) : (
                  <p className="notice notice--info" role="status">
                    正在载入画布（L1）… 正文已可先阅读。
                  </p>
                )}
                <div className="stage-viewport">
                  <div className="reader-stage reader-stage--static">
                    <ArticleBodyView body={article.data.body} rootRef={previewRootRef} />
                  </div>
                </div>
              </div>
              <aside className="reader-side" aria-label="阅读与标注面板">
                <section className="panel">
                  <p className="hint">画布加载完成后，这里会显示语法拆解与标注工具。</p>
                </section>
              </aside>
            </div>
          )}
        </>
      ) : null}
    </div>
  );
}
