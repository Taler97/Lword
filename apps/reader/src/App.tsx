import { useEffect } from 'react';
import { parseRoute, useRouter, Link } from './router';
import { useSession } from './session';
import { AppHeader } from './ui/AppHeader';
import { LoginPage } from './features/auth/LoginPage';
import { ArticlesPage } from './features/articles/ArticlesPage';
import { ReaderPage } from './features/reader/ReaderPage';

function nextFromCurrent(pathname: string): string {
  return pathname === '/reader/' || pathname === '/reader' ? '/reader/' : pathname;
}

export default function App() {
  const { location, navigate } = useRouter();
  const { token } = useSession();
  const route = parseRoute(location.pathname);
  const routeKey = route.name === 'article' ? `${route.name}:${route.articleUid}` : route.name;

  useEffect(() => {
    if ((routeKey === 'list' || routeKey.startsWith('article:')) && !token) {
      const next = routeKey === 'list' ? '/reader/' : nextFromCurrent(location.pathname);
      navigate(`/reader/login?next=${encodeURIComponent(next)}`, { replace: true });
    }
  }, [routeKey, token, location.pathname, navigate]);

  return (
    <div className="app-shell">
      <AppHeader />
      <main className="app-main">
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
