import { useEffect } from 'react';
import { parseRoute, useRouter, Link } from './router';
import { useSession } from './session';
import { AppHeader } from './ui/AppHeader';
import { LoginPage } from './features/auth/LoginPage';
import { ArticlesPage } from './features/articles/ArticlesPage';
import { ReaderPage } from './features/reader/ReaderPage';
import { ArticleReaderPage } from './features/article-reader/ArticleReaderPage';

function nextFromCurrent(pathname: string, search: string): string {
  return pathname === '/reader/' || pathname === '/reader' ? '/reader/' : `${pathname}${search}`;
}

export default function App() {
  const { location, navigate } = useRouter();
  const { token } = useSession();
  const route = parseRoute(location.pathname, location.search);
  const isArticleOnly = route.name === 'articleOnly';
  const protectedRoute = route.name === 'list' || route.name === 'article' || isArticleOnly;

  useEffect(() => {
    if (protectedRoute && !token) {
      const next =
        route.name === 'list' ? '/reader/' : nextFromCurrent(location.pathname, location.search);
      navigate(`/reader/login?next=${encodeURIComponent(next)}`, { replace: true });
    }
  }, [protectedRoute, route.name, token, location.pathname, location.search, navigate]);

  return (
    <div className={isArticleOnly ? 'app-shell app-shell--article-reader' : 'app-shell'}>
      {!isArticleOnly && <AppHeader />}
      <main className={isArticleOnly ? 'app-main app-main--article-reader' : 'app-main'}>
        {route.name === 'login' && <LoginPage />}
        {route.name === 'list' &&
          (token ? (
            <ArticlesPage />
          ) : (
            <p className="page-status" role="status">
              正在前往登录…
            </p>
          ))}
        {route.name === 'article' &&
          (token ? (
            <ReaderPage key={route.articleUid} articleUid={route.articleUid} />
          ) : (
            <p className="page-status" role="status">
              正在前往登录…
            </p>
          ))}
        {route.name === 'articleOnly' &&
          (token ? (
            <ArticleReaderPage key={route.articleUid} articleUid={route.articleUid} />
          ) : (
            <p className="page-status" role="status">
              正在前往登录…
            </p>
          ))}
        {route.name === 'notFound' && (
          <section className="state-panel">
            <p className="eyebrow">404</p>
            <h1>这条阅读路线不存在</h1>
            <p>地址可能拼写有误，或者文章已经下架。</p>
            <Link to="/reader/" className="button button--primary">
              返回文章列表
            </Link>
          </section>
        )}
      </main>
    </div>
  );
}
